package articles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vetchium/src/typespec/common"
	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
	"backend/internal/shardtest"
)

const authorNumber = 73

// logBuffer collects the log lines of concurrent requests.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type account struct{ did, token string }

// authorHarness serves the author operations against a real database. The
// server's pool is the application role, so the audit and country shard
// guards apply.
type authorHarness struct {
	t       *testing.T
	ctx     context.Context
	owner   *pgxpool.Pool
	app     *pgxpool.Pool
	server  *hubruntime.Server
	logs    *logBuffer
	handler map[string]http.Handler
	keys    int
	mu      sync.Mutex
}

func newAuthorHarness(t *testing.T) *authorHarness {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	owner := shardtest.OwnerPool(t, databaseURL)
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE vetchium_app")
		return err
	}
	app, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	logs := &logBuffer{}
	s := &hubruntime.Server{
		Runtime: apiserver.New(app, slog.New(slog.NewJSONHandler(
			logs, &slog.HandlerOptions{Level: slog.LevelDebug}))),
		Queries: sqlc.New(app), TenantID: "sgp", Keys: shardtest.Keys{},
		CredentialKey: [32]byte{9}, ArticleImages: &imageStoreStub{},
	}
	h := &authorHarness{
		t: t, ctx: ctx, owner: owner, app: app, server: s, logs: logs,
		handler: map[string]http.Handler{},
	}
	for name, handler := range map[string]http.HandlerFunc{
		"create": Create(s), "autosave": Autosave(s),
		"save-version": SaveVersion(s), "set-slug": SetSlug(s),
		"publish": Publish(s), "unpublish": Unpublish(s), "delete": Delete(s),
		"list-mine": ListMine(s), "count-mine": CountMine(s),
		"get-mine": GetMine(s), "list-versions": ListVersions(s),
		"get-version": GetVersion(s),
	} {
		h.handler[name] = middleware.HubAuth(s)(handler)
	}
	return h
}

func (h *authorHarness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.owner.Exec(h.ctx, sql, args...); err != nil {
		h.t.Fatal(err)
	}
}

func (h *authorHarness) count(sql string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.owner.QueryRow(h.ctx, sql, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *authorHarness) user(plan string) account {
	h.t.Helper()
	id, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		h.t.Fatal(err)
	}
	did := dbvalue.FormatUUID(id)
	suffix := did[len(did)-12:]
	a := account{did: did, token: "session-" + did}
	hash := sha256.Sum256([]byte(a.token))
	h.t.Cleanup(func() {
		ctx := context.Background()
		for _, sql := range []string{
			`DELETE FROM vetchium.audit_events
			    WHERE actor_id = $1 OR subject_hub_user_did = $1::uuid`,
			`DELETE FROM vetchium.idempotency_ledger WHERE binding_id = $1`,
			`DELETE FROM vetchium.hub_timeline_entries
			    WHERE reader_hub_user_did = $1::uuid`,
			`DELETE FROM vetchium.hub_post_fanouts WHERE post_id IN (
			    SELECT post_id FROM vetchium.hub_posts
			    WHERE author_hub_user_did = $1::uuid)`,
			`DELETE FROM vetchium.hub_posts
			    WHERE author_hub_user_did = $1::uuid`,
			`DELETE FROM vetchium.hub_users WHERE hub_user_did = $1::uuid`,
		} {
			if _, err := h.owner.Exec(ctx, sql, did); err != nil {
				h.t.Errorf("clean up: %v", err)
			}
		}
	})
	h.exec(`INSERT INTO vetchium.hub_users (hub_user_did, handle,
	        email_address, email_digest, display_name, password_hash,
	        resident_country, hub_plan_oid, country_shard_id)
	    VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Ada Lovelace',
	        'test-hash', 'DE', 'hub-free-tier', $4)`,
		did, "author00-"+suffix[:11], "author-"+suffix+"@shard.example",
		authorNumber)
	h.exec(`INSERT INTO vetchium.hub_sessions (hub_user_did,
	        session_token_hash, expires_at, country_shard_id)
	    VALUES ($1, $2, now() + interval '1 hour', $3)`,
		did, hash[:], authorNumber)
	if plan != "hub-free-tier" {
		h.plan(a, plan)
	}
	return a
}

func (h *authorHarness) plan(a account, plan string) {
	h.t.Helper()
	if plan == "hub-free-tier" {
		h.exec(`UPDATE vetchium.hub_users SET hub_plan_oid = $2,
		        subscription_billing_interval = NULL,
		        subscription_anchor_at = NULL,
		        subscription_period_start = NULL,
		        subscription_period_end = NULL
		    WHERE hub_user_did = $1`, a.did, plan)
		return
	}
	h.exec(`UPDATE vetchium.hub_users SET hub_plan_oid = $2,
	        subscription_billing_interval = 'month',
	        subscription_anchor_at = now(), subscription_period_start = now(),
	        subscription_period_end = now() + interval '1 month'
	    WHERE hub_user_did = $1`, a.did, plan)
}

func (h *authorHarness) key() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.keys++
	return fmt.Sprintf("article-key-%016d", h.keys)
}

// send is safe to call from several goroutines.
func (h *authorHarness) send(
	a account, operation, key string, body any,
) *httptest.ResponseRecorder {
	payload, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	request := httptest.NewRequest(http.MethodPost,
		"/api/hub/articles/"+operation, bytes.NewReader(payload))
	request.Header.Set("Authorization", "Bearer "+a.token)
	request.Header.Set("Content-Type", "application/json")
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	response := httptest.NewRecorder()
	h.handler[operation].ServeHTTP(response, request)
	return response
}

// call sends operation and decodes a success into out.
func (h *authorHarness) call(
	a account, operation, key string, body any, status int, out any,
) {
	h.t.Helper()
	response := h.send(a, operation, key, body)
	if response.Code != status {
		h.t.Fatalf("%s = %d %s", operation, response.Code, response.Body)
	}
	if out == nil {
		return
	}
	if err := json.Unmarshal(response.Body.Bytes(), out); err != nil {
		h.t.Fatal(err)
	}
}

func (h *authorHarness) refused(
	a account, operation, key string, body any, status int, problemType string,
) map[string]any {
	h.t.Helper()
	var details map[string]any
	h.call(a, operation, key, body, status, &details)
	if details["type"] != problemType {
		h.t.Fatalf("%s problem = %v, want %s", operation, details, problemType)
	}
	return details
}

func (h *authorHarness) create(a account, title string) articlesspec.MyArticle {
	h.t.Helper()
	var article articlesspec.MyArticle
	h.call(a, "create", h.key(),
		articlesspec.CreateArticleRequest{Title: &title}, 201, &article)
	return article
}

func (h *authorHarness) autosave(
	a account, id articlesspec.ArticleID, revision int32, title, body string,
	tags ...common.OpeningTagOID,
) articlesspec.ArticleStatus {
	h.t.Helper()
	var status articlesspec.ArticleStatus
	h.call(a, "autosave", "", articlesspec.AutosaveArticleRequest{
		ArticleID: id, Revision: revision, Title: title, Body: body,
		Tags: tags,
	}, 200, &status)
	return status
}

func (h *authorHarness) save(
	a account, id articlesspec.ArticleID, revision int32,
) articlesspec.ArticleStatus {
	h.t.Helper()
	var status articlesspec.ArticleStatus
	h.call(a, "save-version", h.key(), articlesspec.SaveArticleVersionRequest{
		ArticleID: id, Revision: revision,
	}, 200, &status)
	return status
}

func (h *authorHarness) publish(
	a account, id articlesspec.ArticleID, revision int32,
) articlesspec.ArticleStatus {
	h.t.Helper()
	var status articlesspec.ArticleStatus
	h.call(a, "publish", "", articlesspec.PublishArticleRequest{
		ArticleID: id, Revision: revision,
	}, 200, &status)
	return status
}

func (h *authorHarness) setSlug(
	a account, id articlesspec.ArticleID, slug string,
) {
	h.t.Helper()
	h.call(a, "set-slug", "", articlesspec.SetArticleSlugRequest{
		ArticleID: id, Slug: slug,
	}, 200, nil)
}

type storedPost struct {
	state          string
	tags           []string
	revision       int32
	version        int64
	replies        int
	allow          bool
	created        time.Time
	edited         *time.Time
	fanouts        int
	timeline       int
	versionsStored int
}

func (h *authorHarness) post(a account, id articlesspec.ArticleID) storedPost {
	h.t.Helper()
	var p storedPost
	err := h.owner.QueryRow(h.ctx, `SELECT state, tag_oids, revision,
	        version, COALESCE((SELECT c.reply_count
	            FROM vetchium.hub_post_counters AS c
	            WHERE c.post_id = p.post_id), 0), allow_replies, created_at,
	        edited_at,
	        (SELECT count(*) FROM vetchium.hub_post_fanouts AS f
	            WHERE f.post_id = p.post_id),
	        (SELECT count(*) FROM vetchium.hub_timeline_entries AS e
	            WHERE e.post_id = p.post_id
	                AND e.reader_hub_user_did = $2::uuid),
	        (SELECT count(*) FROM vetchium.hub_article_versions AS v
	            WHERE v.article_id = p.post_id)
	    FROM vetchium.hub_posts AS p WHERE post_id = $1`, id, a.did).Scan(
		&p.state, &p.tags, &p.revision, &p.version, &p.replies, &p.allow,
		&p.created, &p.edited, &p.fanouts, &p.timeline, &p.versionsStored)
	if err != nil {
		h.t.Fatal(err)
	}
	return p
}

func TestArticleAuthorIntegration(t *testing.T) {
	h := newAuthorHarness(t)
	author := h.user("hub-free-tier")
	other := h.user("hub-silver-tier")

	planType := planRequired().ProblemDetails().Type
	h.refused(author, "create", h.key(), struct{}{}, 403, planType)
	h.plan(author, "hub-silver-tier")

	key := h.key()
	const title = "Secret title zebra"
	const body = "Secret words giraffe.\n\nMore of them."
	var first, replay articlesspec.MyArticle
	titled := title
	create := articlesspec.CreateArticleRequest{Title: &titled}
	h.call(author, "create", key, create, 201, &first)
	h.call(author, "create", key, create, 201, &replay)
	if replay.ArticleID != first.ArticleID || first.Revision != 1 ||
		first.LatestVersion != 0 || first.State != articlesspec.StateDraft ||
		!first.HasUnsavedChanges || first.Images == nil {
		t.Fatalf("create = %+v, replay %+v", first, replay)
	}
	id := first.ArticleID

	// Two autosaves with one revision: the second writes nothing.
	status := h.autosave(author, id, 1, title, body, "golang")
	if status.Revision != 2 || !status.HasUnsavedChanges {
		t.Fatalf("autosave = %+v", status)
	}
	stale := articlesspec.AutosaveArticleRequest{
		ArticleID: id, Revision: 1, Title: "lost", Body: "lost",
	}
	conflict := hubproblem.HubArticleConflictError.Type
	h.refused(author, "autosave", "", stale, 409, conflict)
	unknown := articlesspec.AutosaveArticleRequest{
		ArticleID: id, Revision: 2, Title: title, Body: body,
		Tags: []common.OpeningTagOID{"no-such-tag"},
	}
	h.refused(author, "autosave", "", unknown, 422,
		hubproblem.HubPostTagUnknownError(nil).Type)
	notFound := hubproblem.HubArticleNotFoundError.Type
	unknown.Tags = nil
	h.refused(other, "autosave", "", unknown, 404, notFound)
	h.refused(other, "get-mine", "",
		articlesspec.GetMyArticleRequest{ArticleID: id}, 404, notFound)
	h.refused(other, "list-versions", "",
		articlesspec.ListArticleVersionsRequest{ArticleID: id}, 404, notFound)
	var none articlesspec.ListArticleVersionsResponse
	h.call(author, "list-versions", "",
		articlesspec.ListArticleVersionsRequest{ArticleID: id}, 200, &none)
	if len(none.Versions) != 0 {
		t.Fatalf("versions = %+v", none)
	}

	// An incomplete Article is not published.
	details := h.refused(author, "publish", "",
		articlesspec.PublishArticleRequest{ArticleID: id, Revision: 2}, 422,
		hubproblem.HubArticleIncompleteError(nil).Type)
	if got := fmt.Sprint(details["missing"]); got != "[slug]" {
		t.Fatalf("missing = %s", got)
	}
	h.setSlug(author, id, "secret-slug-okapi")

	// A replayed Save version makes one version.
	saveKey := h.key()
	saveRequest := articlesspec.SaveArticleVersionRequest{
		ArticleID: id, Revision: 2,
	}
	var saved, again articlesspec.ArticleStatus
	h.call(author, "save-version", saveKey, saveRequest, 200, &saved)
	h.call(author, "save-version", saveKey, saveRequest, 200, &again)
	if saved.LatestVersion != 1 || again.LatestVersion != 1 ||
		saved.HasUnsavedChanges || h.count(
		`SELECT count(*) FROM vetchium.hub_article_versions
		    WHERE article_id = $1`, id) != 1 {
		t.Fatalf("save = %+v, replay %+v", saved, again)
	}

	published := h.publish(author, id, 2)
	before := h.post(author, id)
	if published.State != articlesspec.StatePublished ||
		published.LatestVersion != 1 || published.FirstPublishedAt == nil ||
		before.state != "live" || before.fanouts != 1 ||
		before.timeline != 1 || !before.allow || before.revision != 1 ||
		!before.created.Equal(*published.FirstPublishedAt) {
		t.Fatalf("publish = %+v, post %+v", published, before)
	}
	// Publish without a change writes nothing.
	audits := `SELECT count(*) FROM vetchium.audit_events WHERE actor_id = $1`
	writes := h.count(audits, author.did)
	h.publish(author, id, 2)
	if h.count(audits, author.did) != writes ||
		h.post(author, id).version != before.version {
		t.Fatal("publish of an unchanged Article wrote")
	}

	// A save of a published Article shows at once and needs a title and text.
	h.autosave(author, id, 2, "", "  \n", "golang")
	details = h.refused(author, "save-version", h.key(),
		articlesspec.SaveArticleVersionRequest{ArticleID: id, Revision: 3}, 422,
		hubproblem.HubArticleIncompleteError(nil).Type)
	if got := fmt.Sprint(details["missing"]); got != "[title body]" {
		t.Fatalf("missing = %s", got)
	}
	h.autosave(author, id, 3, title, body+" again", "rust")
	h.save(author, id, 4)
	edited := h.post(author, id)
	if edited.revision != 2 || edited.edited == nil ||
		!slices.Equal(edited.tags, []string{"rust"}) {
		t.Fatalf("edited post = %+v", edited)
	}

	// Unpublish keeps the replies; the next publish shows the same post.
	h.exec(`INSERT INTO vetchium.hub_post_counters (post_id, reply_count,
	        country_shard_id)
	    VALUES ($1, 3, $2)
	    ON CONFLICT (post_id, country_shard_id)
	    DO UPDATE SET reply_count = 3`, id, authorNumber)
	unpublish := articlesspec.UnpublishArticleRequest{ArticleID: id}
	h.call(author, "unpublish", "", unpublish, 204, nil)
	h.refused(author, "unpublish", "", unpublish, 404, notFound)
	if got := h.post(author, id).state; got != "unpublished" {
		t.Fatalf("post state = %s", got)
	}
	h.autosave(author, id, 4, title, body+" hidden", "golang")
	h.save(author, id, 5)
	if got := h.post(author, id); got.revision != 2 {
		t.Fatalf("a hidden post changed: %+v", got)
	}
	closed := false
	var republished articlesspec.ArticleStatus
	h.call(author, "publish", "", articlesspec.PublishArticleRequest{
		ArticleID: id, Revision: 5, AllowReplies: &closed,
	}, 200, &republished)
	after := h.post(author, id)
	if after.state != "live" || !after.created.Equal(before.created) ||
		after.replies != 3 || after.allow || after.fanouts != 1 ||
		after.timeline != 1 || after.revision != 3 ||
		!slices.Equal(after.tags, []string{"golang"}) ||
		!republished.FirstPublishedAt.Equal(*published.FirstPublishedAt) {
		t.Fatalf("republish = %+v, post %+v", republished, after)
	}

	// Eleven and more versions keep the newest ten (ART-VER-004).
	for range 9 {
		h.save(author, id, 5)
	}
	var versions articlesspec.ListArticleVersionsResponse
	h.call(author, "list-versions", "",
		articlesspec.ListArticleVersionsRequest{ArticleID: id}, 200, &versions)
	if len(versions.Versions) != 10 || versions.Versions[0].Version != 12 ||
		versions.Versions[9].Version != 3 {
		t.Fatalf("versions = %+v", versions)
	}
	h.refused(author, "get-version", "",
		articlesspec.GetArticleVersionRequest{ArticleID: id, Version: 2}, 404,
		notFound)
	var version articlesspec.ArticleVersion
	h.call(author, "get-version", "",
		articlesspec.GetArticleVersionRequest{ArticleID: id, Version: 3}, 200,
		&version)
	if version.Title != title || version.Body == "" || version.Images == nil {
		t.Fatalf("version = %+v", version)
	}

	// A slug is one author's; another author can use it.
	second := h.create(author, "Second")
	h.refused(author, "set-slug", "", articlesspec.SetArticleSlugRequest{
		ArticleID: second.ArticleID, Slug: "secret-slug-okapi",
	}, 409, hubproblem.HubArticleSlugTakenError.Type)
	theirs := h.create(other, "Theirs")
	h.setSlug(other, theirs.ArticleID, "secret-slug-okapi")

	checkAuthorLists(t, h, author, id, second.ArticleID)

	// A downgrade keeps every read, unpublish, and delete (ART-GEN-003).
	h.plan(author, "hub-free-tier")
	h.refused(author, "autosave", "", articlesspec.AutosaveArticleRequest{
		ArticleID: id, Revision: 5, Title: title, Body: body,
	}, 403, planType)
	h.refused(author, "save-version", h.key(),
		articlesspec.SaveArticleVersionRequest{ArticleID: id, Revision: 5},
		403, planType)
	h.refused(author, "publish", "",
		articlesspec.PublishArticleRequest{ArticleID: id, Revision: 5},
		403, planType)
	h.refused(author, "set-slug", "", articlesspec.SetArticleSlugRequest{
		ArticleID: id, Slug: "other",
	}, 403, planType)
	var mine articlesspec.MyArticle
	h.call(author, "get-mine", "",
		articlesspec.GetMyArticleRequest{ArticleID: id}, 200, &mine)
	h.call(author, "unpublish", "", unpublish, 204, nil)

	// Delete in each state: unpublished, draft, and published.
	remove := articlesspec.DeleteArticleRequest{ArticleID: id}
	h.refused(other, "delete", "", remove, 404, notFound)
	h.call(author, "delete", "", remove, 204, nil)
	h.refused(author, "delete", "", remove, 404, notFound)
	h.call(author, "delete", "",
		articlesspec.DeleteArticleRequest{ArticleID: second.ArticleID},
		204, nil)
	h.setSlug(other, theirs.ArticleID, "theirs")
	h.autosave(other, theirs.ArticleID, 1, "Theirs", "text")
	h.publish(other, theirs.ArticleID, 2)
	h.call(other, "delete", "",
		articlesspec.DeleteArticleRequest{ArticleID: theirs.ArticleID}, 204, nil)
	for _, gone := range []articlesspec.ArticleID{id, theirs.ArticleID} {
		if h.count(`SELECT count(*) FROM vetchium.hub_posts
		    WHERE post_id = $1 AND state = 'removed'`, gone) != 1 {
			t.Fatalf("post of %s is not removed", gone)
		}
	}
	if h.count(`SELECT count(*) FROM vetchium.hub_articles
	    WHERE author_hub_user_did IN ($1::uuid, $2::uuid)`,
		author.did, other.did) != 0 {
		t.Fatal("an Article row stayed")
	}

	// Neither a log line nor an audit record holds a title, a text, or a
	// slug (ART-GEN-005).
	logs := h.logs.String()
	for _, secret := range []string{"zebra", "giraffe", "okapi"} {
		if strings.Contains(logs, secret) {
			t.Errorf("a log line holds %q", secret)
		}
		if h.count(`SELECT count(*) FROM vetchium.audit_events
		    WHERE actor_id = $1 AND payload::text LIKE '%' || $2 || '%'`,
			author.did, secret) != 0 {
			t.Errorf("an audit record holds %q", secret)
		}
	}
	if h.count(`SELECT count(*) FROM vetchium.audit_events
	    WHERE actor_id = $1 AND country_shard_id <> $2`,
		author.did, authorNumber) != 0 {
		t.Error("an audit event of another number")
	}
}

func checkAuthorLists(
	t *testing.T, h *authorHarness, author account,
	published, draft articlesspec.ArticleID,
) {
	t.Helper()
	var counts articlesspec.ArticleCounts
	h.call(author, "count-mine", "", struct{}{}, 200, &counts)
	if counts != (articlesspec.ArticleCounts{
		Draft: 1, Published: 1, Limit: articlesspec.MaxArticles,
	}) {
		t.Fatalf("counts = %+v", counts)
	}
	one := int32(1)
	var page, rest articlesspec.ListMyArticlesResponse
	h.call(author, "list-mine", "",
		articlesspec.ListMyArticlesRequest{Limit: &one}, 200, &page)
	if len(page.Articles) != 1 || page.Articles[0].ArticleID != draft ||
		page.NextPaginationKey == nil {
		t.Fatalf("first page = %+v", page)
	}
	h.call(author, "list-mine", "", articlesspec.ListMyArticlesRequest{
		Limit: &one, PaginationKey: page.NextPaginationKey,
	}, 200, &rest)
	if len(rest.Articles) != 1 || rest.Articles[0].ArticleID != published ||
		rest.NextPaginationKey != nil {
		t.Fatalf("second page = %+v", rest)
	}
	state := articlesspec.StatePublished
	var only articlesspec.ListMyArticlesResponse
	h.call(author, "list-mine", "",
		articlesspec.ListMyArticlesRequest{State: &state}, 200, &only)
	if len(only.Articles) != 1 || only.Articles[0].ArticleID != published {
		t.Fatalf("published = %+v", only)
	}
	// A key does not move to another state filter.
	h.refused(author, "list-mine", "", articlesspec.ListMyArticlesRequest{
		State: &state, PaginationKey: page.NextPaginationKey,
	}, 400, "vetchium-problem-details/invalid-pagination-key")
}

// Concurrent writes of one Article serialize on its lock (ART-VER-006).
func TestArticleConcurrentWritesIntegration(t *testing.T) {
	h := newAuthorHarness(t)
	author := h.user("hub-silver-tier")
	article := h.create(author, "Race")
	id := article.ArticleID

	together := func(operation string, body any, keyed bool) []int {
		t.Helper()
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for index := range codes {
			key := ""
			if keyed {
				key = h.key()
			}
			wg.Go(func() {
				response := h.send(author, operation, key, body)
				codes[index] = response.Code
				if response.Code >= 500 {
					t.Errorf("%s = %s", operation, response.Body)
				}
			})
		}
		wg.Wait()
		slices.Sort(codes)
		return codes
	}

	codes := together("autosave", articlesspec.AutosaveArticleRequest{
		ArticleID: id, Revision: 1, Title: "Race", Body: "text",
	}, false)
	if !slices.Equal(codes, []int{200, 409}) {
		t.Fatalf("two autosaves = %v", codes)
	}
	h.setSlug(author, id, "race")
	codes = together("publish", articlesspec.PublishArticleRequest{
		ArticleID: id, Revision: 2,
	}, false)
	first := h.post(author, id)
	if !slices.Equal(codes, []int{200, 200}) || first.versionsStored != 1 ||
		first.fanouts != 1 || first.timeline != 1 {
		t.Fatalf("two publishes = %v, %+v", codes, first)
	}
	codes = together("save-version", articlesspec.SaveArticleVersionRequest{
		ArticleID: id, Revision: 2,
	}, true)
	saved := h.post(author, id)
	if !slices.Equal(codes, []int{200, 200}) || saved.versionsStored != 3 ||
		saved.revision != 3 {
		t.Fatalf("two saves = %v, %+v", codes, saved)
	}
}

// The references of an Article follow its working copy and newest version
// (ART-IMG-002, ART-IMG-003), and a read signs the images the text names.
func TestArticleImageRefsIntegration(t *testing.T) {
	h := newAuthorHarness(t)
	author := h.user("hub-silver-tier")
	image := func(owner account) string {
		t.Helper()
		var id string
		err := h.owner.QueryRow(h.ctx, `INSERT INTO
		        vetchium.hub_article_image_objects (hub_user_did, format,
		        byte_size, width, height, content_sha256, state,
		        unreferenced_at, country_shard_id)
		    VALUES ($1, 'png', 1, 20, 16, sha256('x'::bytea), 'active', now(),
		        $2) RETURNING object_id`, owner.did, authorNumber).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	unused := func(id string) bool {
		t.Helper()
		return h.count(`SELECT count(*) FROM vetchium.hub_article_image_objects
		    WHERE object_id = $1 AND unreferenced_at IS NOT NULL`, id) == 1
	}
	first, second := image(author), image(author)
	foreign := image(h.user("hub-silver-tier"))
	text := func(ids ...string) string {
		body := "text"
		for _, id := range ids {
			body += "\n\n![alt](article-image:" + id + ")"
		}
		return body
	}
	id := h.create(author, "Images").ArticleID
	h.autosave(author, id, 1, "Images", text(first, foreign))
	if unused(first) || !unused(second) || !unused(foreign) {
		t.Fatal("autosave references are wrong")
	}
	var mine articlesspec.MyArticle
	h.call(author, "get-mine", "",
		articlesspec.GetMyArticleRequest{ArticleID: id}, 200, &mine)
	if len(mine.Images) != 1 || mine.Images[0].ImageID != first ||
		mine.Images[0].Width != 20 || mine.Images[0].URL == "" {
		t.Fatalf("images = %+v", mine.Images)
	}
	h.save(author, id, 2)
	// The newest version still names the first image.
	h.autosave(author, id, 2, "Images", text(second))
	if unused(first) || unused(second) {
		t.Fatal("a newest version's image is marked unused")
	}
	h.save(author, id, 3)
	if !unused(first) || unused(second) {
		t.Fatal("the dropped image is not marked unused")
	}
	var old articlesspec.ArticleVersion
	h.call(author, "get-version", "",
		articlesspec.GetArticleVersionRequest{ArticleID: id, Version: 1}, 200,
		&old)
	if len(old.Images) != 1 || old.Images[0].ImageID != first {
		t.Fatalf("old version images = %+v", old.Images)
	}
	h.call(author, "delete", "",
		articlesspec.DeleteArticleRequest{ArticleID: id}, 204, nil)
	if !unused(second) {
		t.Fatal("delete kept a reference")
	}
}
