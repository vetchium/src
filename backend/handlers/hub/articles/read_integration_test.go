package articles

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	profilespec "github.com/vetchium/src/typespec/hub/profile"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/handlers/hub/posts"
	"backend/handlers/mesh"
	"backend/internal/apiserver"
	"backend/internal/countryshards"
	"backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	"backend/internal/directoryclient/directorytest"
	"backend/internal/meshapi"
	"backend/internal/meshidentity"
	"backend/internal/middleware"
	"backend/internal/postsclient"
)

const readRelayCredential = "read-relay-credential"

// readHarness adds the readers of an Article to the author harness: a
// directory that homes every account at home, and the relay of that tenant.
type readHarness struct {
	*authorHarness
	home    directoryspec.TenantID
	handles map[string]string
	client  *postsclient.Client
	mesh    *meshapi.Server
}

func newReadHarness(t *testing.T) *readHarness {
	t.Helper()
	h := &readHarness{
		authorHarness: newAuthorHarness(t), home: "sgp",
		handles: map[string]string{},
	}
	directory := httptest.NewServer(directorytest.Handler(
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, "/resolve-profile-slug") {
				var request directoryspec.ResolveProfileSlugRequest
				_ = json.NewDecoder(r.Body).Decode(&request)
				_ = json.NewEncoder(w).Encode(
					directoryspec.ResolveProfileSlugResponse{
						HubUserDID: hubspec.HubUserDID(h.handles[request.Slug]),
						Slug:       request.Slug,
						Kind:       directoryspec.ProfileSlugKindHandle,
						CountryShardID: directorytest.ShardOf(
							h.home),
						CountryShardVersion: 1,
					})
				return
			}
			var request directoryspec.ResolvePrincipalRequest
			_ = json.NewDecoder(r.Body).Decode(&request)
			_ = json.NewEncoder(w).Encode(
				directoryspec.ResolvePrincipalResponse{
					PrincipalType:       request.PrincipalType,
					PrincipalDID:        request.PrincipalDID,
					CountryShardID:      directorytest.ShardOf(h.home),
					CountryShardVersion: 1,
				})
		}))
	t.Cleanup(directory.Close)
	directoryClient := directoryclient.New(
		directory.URL, "/directory", "", time.Second)
	shards := countryshards.NewTable(directoryClient, nil, "sgp")
	if err := shards.Refresh(h.ctx); err != nil {
		t.Fatal(err)
	}

	app := h.app
	h.mesh = &meshapi.Server{
		Runtime: apiserver.New(app, slog.New(
			slog.NewTextHandler(io.Discard, nil))),
		TenantID: "sgp", Credential: readRelayCredential,
		Queries: sqlc.New(app), ArticleImages: &imageStoreStub{},
		Directory: directoryClient, Shards: shards,
		Posts: postsclient.NewPeer(nil, time.Second),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mesh/articles/get", mesh.RelayGetArticle(h.mesh))
	mux.HandleFunc("POST /mesh/posts/list", mesh.RelayListPosts(h.mesh))
	mux.HandleFunc("POST /mesh/posts/get-many",
		mesh.RelayGetManyPosts(h.mesh))
	mux.HandleFunc("POST /mesh/posts/read-quote-target",
		mesh.RelayReadQuoteTarget(h.mesh))
	mux.HandleFunc("POST /mesh/posts/read-embeds",
		mesh.RelayReadEmbeds(h.mesh))
	mux.HandleFunc("POST /mesh/posts/list-quotes",
		mesh.RelayListQuotes(h.mesh))
	relay := httptest.NewServer(mux)
	t.Cleanup(relay.Close)
	h.client = postsclient.NewRelay(
		relay.URL, readRelayCredential, 5*time.Second)

	h.server.Directory = directoryClient
	h.server.Shards = shards
	h.server.Posts = h.client
	for name, handler := range map[string]http.HandlerFunc{
		"get": Get(h.server), "post": posts.Get(h.server),
		"posts": posts.List(h.server), "timeline": posts.ListTimeline(h.server),
		"quote": posts.CreateQuote(h.server), "repeat": posts.Repeat(h.server),
		"quotes": posts.ListQuotes(h.server),
	} {
		h.handler[name] = middleware.HubAuth(h.server)(handler)
	}
	return h
}

func (h *readHarness) handle(a account) string {
	h.t.Helper()
	var handle string
	if err := h.owner.QueryRow(h.ctx, `SELECT handle FROM vetchium.hub_users
	    WHERE hub_user_did = $1`, a.did).Scan(&handle); err != nil &&
		err != pgx.ErrNoRows {
		h.t.Fatal(err)
	}
	h.handles[handle] = a.did
	return handle
}

// follow puts a post of author into the reader's Timeline, as fan-out does.
func (h *readHarness) follow(
	reader, author account, postID string, shard directoryspec.CountryShardID,
) {
	h.t.Helper()
	h.exec(`INSERT INTO vetchium.hub_timeline_entries (reader_hub_user_did,
	        author_hub_user_did, author_handle, author_country_shard_id,
	        post_id, entry_at, country_shard_id)
	    VALUES ($1, $2, $3, $4, $5, now(), $6)`,
		reader.did, author.did, h.handle(author), shard, postID, authorNumber)
}

func TestArticleReadIntegration(t *testing.T) {
	h := newReadHarness(t)
	author := h.user("hub-silver-tier")
	reader := h.user("hub-silver-tier")
	authorHandle, readerHandle := h.handle(author), h.handle(reader)
	var image string
	if err := h.owner.QueryRow(h.ctx, `INSERT INTO
	        vetchium.hub_article_image_objects (hub_user_did, format,
	        byte_size, width, height, content_sha256, state,
	        unreferenced_at, country_shard_id)
	    VALUES ($1, 'png', 1, 20, 16, sha256('x'::bytea), 'active', now(),
	        $2) RETURNING object_id`, author.did, authorNumber).Scan(
		&image); err != nil {
		t.Fatal(err)
	}

	id := h.create(author, "Read me").ArticleID
	text := "First words.\n\n![alt](article-image:" + image + ")"
	h.autosave(author, id, 1, "Read me", text, "golang")
	h.save(author, id, 2)
	h.setSlug(author, id, "read-me")
	h.publish(author, id, 2)
	slug := "read-me"
	postID := postsspec.PostID(id)
	owner := hubspec.HubUserDID(author.did)
	viewer := hubspec.HubUserDID(reader.did)
	address := profilespec.ProfileAddress(authorHandle)

	card := func(name string, post postsspec.Post) {
		t.Helper()
		if post.PostID != postID || post.Kind != postsspec.KindArticle ||
			post.Body != "" || post.Article == nil ||
			post.Article.Title != "Read me" || post.Article.Slug != slug ||
			len(post.Article.Images) != 1 ||
			post.Article.Images[0].ImageID != image ||
			post.Article.Images[0].URL == "" {
			t.Fatalf("%s = %+v, card %+v", name, post, post.Article)
		}
	}
	get := articlesspec.GetArticleRequest{Owner: address, Slug: slug}
	// The same answers hold when another tenant homes the author.
	for _, home := range []directoryspec.TenantID{"sgp", "deu"} {
		h.home, h.mesh.TenantID = home, string(home)
		var article articlesspec.Article
		h.call(reader, "get", "", get, 200, &article)
		card("get at "+string(home), article.Post)
		if article.Body != text || len(article.Images) != 1 {
			t.Fatalf("get at %s = %q, %+v", home, article.Body, article.Images)
		}
		var one postsspec.Post
		h.call(reader, "post", "", postsspec.GetPostRequest{
			Owner: address, PostID: postID,
		}, 200, &one)
		card("posts/get at "+string(home), one)
		kind := postsspec.KindArticle
		for _, filter := range []*postsspec.PostKind{nil, &kind} {
			var list postsspec.ListPostsResponse
			h.call(reader, "posts", "", postsspec.ListPostsRequest{
				Owner: address, Kind: filter,
			}, 200, &list)
			if len(list.Posts) != 1 {
				t.Fatalf("list at %s = %+v", home, list.Posts)
			}
			card("posts/list at "+string(home), list.Posts[0])
		}
	}
	h.home, h.mesh.TenantID = "sgp", "sgp"

	// A quote embeds the Article, and a Repeat names it as its original.
	var quote postsspec.Post
	h.call(reader, "quote", h.key(), postsspec.CreateQuoteRequest{
		Target: postsspec.QuoteTarget{
			Type:  postsspec.QuoteTargetTimelinePost,
			Owner: address, PostID: postID,
		},
		Body: "Worth reading",
	}, 201, &quote)
	h.call(reader, "repeat", h.key(), postsspec.RepeatPostRequest{
		Owner: address, PostID: postID,
	}, 201, nil)

	// The reader's Timeline holds the quote, the Repeat, and the entry of
	// the followed author.
	h.follow(reader, author, string(postID), directorytest.ShardOf("sgp"))
	timeline := func() postsspec.ListTimelineResponse {
		t.Helper()
		var page postsspec.ListTimelineResponse
		h.call(reader, "timeline", "",
			postsspec.ListTimelineRequest{}, 200, &page)
		return page
	}
	seen, embedded := false, false
	for _, post := range timeline().Posts {
		if post.PostID == postID {
			card("timeline", post)
			seen = true
		}
		if post.Embed != nil && post.Embed.Post != nil {
			embedded = post.Embed.Post.Article != nil &&
				post.Embed.Post.Body == ""
		}
	}
	if !seen || !embedded {
		t.Fatalf("timeline holds the Article %v, its embed %v", seen, embedded)
	}

	// The reader's profile shows the Repeat as the Article itself.
	repeats := func() []postsspec.Post {
		t.Helper()
		var page postsspec.ListPostsResponse
		h.call(author, "posts", "", postsspec.ListPostsRequest{
			Owner: profilespec.ProfileAddress(readerHandle),
		}, 200, &page)
		found := []postsspec.Post{}
		for _, post := range page.Posts {
			if post.PostID == postID {
				found = append(found, post)
			}
		}
		return found
	}
	if found := repeats(); len(found) != 1 || found[0].RepeatedBy == nil {
		t.Fatalf("repeat = %+v", found)
	} else {
		card("repeat original", found[0])
	}

	// The same Timeline and Repeat when another tenant homes the author: the
	// stored numbers send each read of the Article through the relay.
	deu := directorytest.ShardOf("deu")
	h.exec(`UPDATE vetchium.hub_timeline_entries
	    SET author_country_shard_id = $2
	    WHERE reader_hub_user_did = $1 AND post_id = $3`,
		reader.did, deu, postID)
	h.exec(`UPDATE vetchium.hub_posts SET quote_owner_country_shard_id = $2
	    WHERE author_hub_user_did = $1
	        AND quote_target_id = $3`, reader.did, deu, postID)
	h.home, h.mesh.TenantID = "deu", "deu"
	seen, embedded = false, false
	for _, post := range timeline().Posts {
		if post.PostID == postID {
			card("timeline from deu", post)
			seen = true
		}
		if post.Embed != nil && post.Embed.Post != nil {
			embedded = post.Embed.Post.Article != nil
		}
	}
	if !seen || !embedded {
		t.Fatalf("timeline from deu: Article %v, embed %v", seen, embedded)
	}
	h.home, h.mesh.TenantID = "sgp", "sgp"

	// The reads that another tenant's hub-api makes.
	viewerName := hubspec.HubHandle(readerHandle)
	reference := []postsspec.MeshPostReference{
		{OwnerHubUserDID: owner, PostID: postID},
	}
	many := postsspec.MeshGetManyPostsRequest{
		ViewerHubUserDID: viewer, ViewerHandle: viewerName, Posts: reference,
	}
	target := postsspec.MeshReadQuoteTargetRequest{
		OwnerHubUserDID: owner, TargetPostID: postID,
		ViewerHubUserDID: viewer, ViewerHandle: viewerName,
	}
	embeds := postsspec.MeshReadEmbedsRequest{
		ViewerHubUserDID: viewer, ViewerHandle: viewerName,
		Items: []postsspec.MeshEmbedReference{{
			OwnerHubUserDID: owner, TargetPostID: postID,
			QuotePostID: quote.PostID, QuoterHubUserDID: viewer,
		}},
	}
	quotes := postsspec.MeshListQuotesRequest{
		OwnerHubUserDID: owner, PostID: postID,
		ViewerHubUserDID: viewer, ViewerHandle: viewerName,
	}
	byArticle := postsspec.KindArticle
	list := postsspec.MeshListPostsRequest{
		OwnerHubUserDID: owner, ViewerHubUserDID: viewer,
		ViewerHandle: viewerName, Kind: &byArticle,
	}
	fetch := articlesspec.MeshGetArticleRequest{
		OwnerHubUserDID: owner, ViewerHubUserDID: viewer,
		ViewerHandle: viewerName, Slug: slug,
	}

	found, err := h.client.GetMany(h.ctx, many)
	if err != nil || found.Results.Results[0].Status != postsspec.MeshPostFound {
		t.Fatalf("get-many = %+v, %v", found, err)
	}
	card("get-many", found.Results.Results[0].Post.Post)
	quoted, err := h.client.ReadQuoteTarget(h.ctx, target)
	if err != nil || quoted.Problem != nil {
		t.Fatalf("quote target = %+v, %v", quoted, err)
	}
	card("quote target", quoted.Value.Post)
	read, err := h.client.ReadEmbeds(h.ctx, embeds)
	if err != nil || read.Problem != nil ||
		read.Value.Results[0].Status != postsspec.MeshEmbedPost {
		t.Fatalf("embeds = %+v, %v", read, err)
	}
	card("embeds", read.Value.Results[0].Post.Post)
	// The Article's quote list, once the author's tenant records the quote.
	h.exec(`INSERT INTO vetchium.hub_post_quotes (target_post_id,
	        quoter_hub_user_did, quoter_handle, quoter_country_shard_id,
	        quote_post_id, country_shard_id)
	    VALUES ($1, $2, $3, $4, $5, $6)`, postID, reader.did, readerHandle,
		directorytest.ShardOf("sgp"), quote.PostID, authorNumber)
	var quoting postsspec.ListQuotesResponse
	h.call(author, "quotes", "", postsspec.ListQuotesRequest{
		Owner: address, PostID: postID,
	}, 200, &quoting)
	if len(quoting.Posts) != 1 || quoting.Posts[0].Embed == nil ||
		quoting.Posts[0].Embed.Post == nil ||
		quoting.Posts[0].Embed.Post.Article == nil {
		t.Fatalf("quote list = %+v", quoting)
	}
	quoters, err := h.client.ListQuotes(h.ctx, quotes)
	if err != nil || quoters.Problem != nil || len(quoters.Value.Quotes) != 1 {
		t.Fatalf("list-quotes = %+v, %v", quoters, err)
	}

	// The peer operation checks that the caller homes the viewer.
	peer := func() *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(fetch)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost,
			"/api/mesh/articles/get", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request = request.WithContext(
			meshidentity.WithTenant(request.Context(), "usa1"))
		response := httptest.NewRecorder()
		mesh.PeerGetArticle(h.mesh).ServeHTTP(response, request)
		return response
	}
	h.home = "usa1"
	if response := peer(); response.Code != 200 {
		t.Fatalf("peer get = %d %s", response.Code, response.Body)
	}
	h.home = "deu"
	if response := peer(); response.Code == 200 {
		t.Fatal("a peer read for a viewer that the caller does not home")
	}
	h.home = "sgp"

	// An unpublished Article shows in no read (ART-PUB-009).
	h.call(author, "unpublish", "", articlesspec.UnpublishArticleRequest{
		ArticleID: id,
	}, 204, nil)
	notFound := hubproblem.HubPostNotFoundError.Type
	for _, home := range []directoryspec.TenantID{"sgp", "deu"} {
		h.home, h.mesh.TenantID = home, string(home)
		h.refused(reader, "get", "", get, 404, notFound)
		h.refused(reader, "post", "", postsspec.GetPostRequest{
			Owner: address, PostID: postID,
		}, 404, notFound)
		var page postsspec.ListPostsResponse
		h.call(reader, "posts", "",
			postsspec.ListPostsRequest{Owner: address}, 200, &page)
		if len(page.Posts) != 0 {
			t.Fatalf("unpublished list at %s = %+v", home, page.Posts)
		}
	}
	h.home, h.mesh.TenantID = "sgp", "sgp"
	if found := repeats(); len(found) != 0 {
		t.Fatalf("a Repeat shows an unpublished Article: %+v", found)
	}
	for _, post := range timeline().Posts {
		if post.PostID == postID || (post.Embed != nil &&
			post.Embed.Post != nil) {
			t.Fatalf("timeline shows an unpublished Article: %+v", post)
		}
	}
	found, err = h.client.GetMany(h.ctx, many)
	if err != nil ||
		found.Results.Results[0].Status != postsspec.MeshPostNotFound {
		t.Fatalf("unpublished get-many = %+v, %v", found, err)
	}
	quoted, err = h.client.ReadQuoteTarget(h.ctx, target)
	if err != nil || quoted.Problem == nil {
		t.Fatalf("unpublished quote target = %+v, %v", quoted, err)
	}
	read, err = h.client.ReadEmbeds(h.ctx, embeds)
	if err != nil || read.Problem != nil ||
		read.Value.Results[0].Post != nil {
		t.Fatalf("unpublished embeds = %+v, %v", read, err)
	}
	quoters, err = h.client.ListQuotes(h.ctx, quotes)
	if err != nil || quoters.Problem == nil {
		t.Fatalf("unpublished list-quotes = %+v, %v", quoters, err)
	}
	listed, err := h.client.List(h.ctx, list)
	if err != nil || listed.Problem != nil || len(listed.List.Items) != 0 {
		t.Fatalf("unpublished list = %+v, %v", listed, err)
	}
	article, err := h.client.GetArticle(h.ctx, fetch)
	if err != nil || article.Problem == nil ||
		article.Problem.Type != notFound {
		t.Fatalf("unpublished article = %+v, %v", article, err)
	}
}

// The longest text passes the mesh, whatever its characters cost in JSON
// (ART-RD-005).
func TestArticleLongestTextOverMeshIntegration(t *testing.T) {
	h := newReadHarness(t)
	author := h.user("hub-silver-tier")
	reader := h.user("hub-silver-tier")
	address := profilespec.ProfileAddress(h.handle(author))
	h.handle(reader)
	// Four bytes a code point, and six bytes a code point once escaped.
	for _, unit := range []string{"\U0001F600", "<"} {
		text := strings.Repeat(unit, articlesspec.MaxBodyLength)
		h.home, h.mesh.TenantID = "sgp", "sgp"
		id := h.create(author, "Long").ArticleID
		h.autosave(author, id, 1, "Long", text)
		h.save(author, id, 2)
		slug := "long-" + string(id)[24:]
		h.setSlug(author, id, slug)
		h.publish(author, id, 2)
		h.home, h.mesh.TenantID = "deu", "deu"
		var article articlesspec.Article
		h.call(reader, "get", "", articlesspec.GetArticleRequest{
			Owner: address, Slug: slug,
		}, 200, &article)
		if article.Body != text {
			t.Fatalf("%q text: got %d bytes, want %d",
				unit, len(article.Body), len(text))
		}
	}
}
