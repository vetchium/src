package articles

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/hub/posts"
)

const validID = ArticleID("0123456789abcdefghij0123456789abcdefghij")

// The same cases as articles.test.ts.
var normalizeCases = map[string]string{
	"Hello":      "hello",
	"İ":          "i\u0307",
	"Ａｂ１":        "ab1",
	"cafe\u0301": "café",
	"ΟΔΟΣ":       "οδος",
	"தமிழ்":      "தமிழ்",
	"日本語":        "日本語",
	"ℌello":      "Hello",
}

var validSlugs = []string{
	"a", "hello-world", "2027", "தமிழ்-மொழி", "日本語の記事", "i\u0307",
	"café", "οδος", "١٢",
	strings.Repeat("a", MaxSlugLength), strings.Repeat("日", MaxSlugLength),
}

var invalidSlugs = []string{
	"", "-a", "a-", "a--b", "a b", "a_b", "a.b", "a/b", "Hello", "İ",
	"ａｂ", "cafe\u0301", "a\u200db", "a\u200cb", "a\u034fb", "a\ufe0fb",
	"a\u3164b", "ℌ", "ǅ", "½", "a\x00",
	strings.Repeat("a", MaxSlugLength+1),
	strings.Repeat("日", MaxSlugLength+1),
}

func TestSlug(t *testing.T) {
	t.Parallel()
	for value, want := range normalizeCases {
		if got := NormalizeSlug(value); got != want {
			t.Errorf("NormalizeSlug(%q) = %q, want %q", value, got, want)
		}
	}
	for _, value := range validSlugs {
		if !IsSlug(value) {
			t.Errorf("%q refused", value)
		}
	}
	for _, value := range invalidSlugs {
		if IsSlug(value) {
			t.Errorf("%q accepted", value)
		}
	}
}

func TestArticleImageIDs(t *testing.T) {
	t.Parallel()
	first := "018f7e32-7b5a-7d31-8fd0-f7e2a852f144"
	second := "118f7e32-7b5a-7d31-8fd0-f7e2a852f144"
	body := "![a](article-image:" + second + ")\n```\n![b](article-image:" +
		first + ")\n```\n![c](article-image:" + second + ") " +
		"![d](article-image:" + strings.ToUpper(first) + ") " +
		"![e](article-image:short) ![f](https://example.com/a.png)"
	if got := ArticleImageIDs(body); !reflect.DeepEqual(got, []string{second, first}) {
		t.Fatalf("ids: %v", got)
	}
	if got := ArticleImageIDs("no images"); got == nil || len(got) != 0 {
		t.Fatalf("want an empty slice, got %#v", got)
	}
}

func imageText(count int) string {
	var text strings.Builder
	for index := range count {
		text.WriteString("![](article-image:018f7e32-7b5a-7d31-8fd0-")
		text.WriteString(strings.Repeat("0", 10))
		text.WriteByte(byte('a' + index/10))
		text.WriteByte(byte('0' + index%10))
		text.WriteString(")\n")
	}
	return text.String()
}

func TestAutosaveRequest(t *testing.T) {
	t.Parallel()
	base := AutosaveArticleRequest{ArticleID: validID, Revision: 1}
	for name, test := range map[string]struct {
		change func(*AutosaveArticleRequest)
		want   []string
	}{
		"empty working copy": {func(*AutosaveArticleRequest) {}, []string{}},
		"title at limit": {func(r *AutosaveArticleRequest) {
			r.Title = strings.Repeat("é", MaxTitleLength)
		}, []string{}},
		"title too long": {func(r *AutosaveArticleRequest) {
			r.Title = strings.Repeat("é", MaxTitleLength+1)
		}, []string{"title"}},
		"title line break": {func(r *AutosaveArticleRequest) {
			r.Title = "a\nb"
		}, []string{"title"}},
		"title NUL": {func(r *AutosaveArticleRequest) {
			r.Title = "a\x00b"
		}, []string{"title"}},
		"body at limit": {func(r *AutosaveArticleRequest) {
			r.Body = strings.Repeat("日", MaxBodyLength)
		}, []string{}},
		"body too long": {func(r *AutosaveArticleRequest) {
			r.Body = strings.Repeat("日", MaxBodyLength+1)
		}, []string{"body"}},
		"body NUL": {func(r *AutosaveArticleRequest) {
			r.Body = "a\x00"
		}, []string{"body"}},
		"images at limit": {func(r *AutosaveArticleRequest) {
			r.Body = imageText(MaxImages)
		}, []string{}},
		"too many images": {func(r *AutosaveArticleRequest) {
			r.Body = imageText(MaxImages + 1)
		}, []string{"body"}},
		"identity": {func(r *AutosaveArticleRequest) {
			r.ArticleID, r.Revision = "x", 0
		}, []string{"article_id", "revision"}},
		"tags": {func(r *AutosaveArticleRequest) {
			r.Tags = []common.OpeningTagOID{"a1", "b1", "c1", "d1"}
		}, []string{"tags"}},
	} {
		request := base
		test.change(&request)
		if got := request.Validate(); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
	request := base
	request.Title, request.Body = "  Title  ", "  indented\n"
	request.Normalize()
	if request.Title != "Title" || request.Body != "  indented\n" {
		t.Fatalf("normalized: %q %q", request.Title, request.Body)
	}
}

func TestCreateRequest(t *testing.T) {
	t.Parallel()
	title := "  Title "
	request := CreateArticleRequest{Title: &title}
	request.Normalize()
	if *request.Title != "Title" || title != "  Title " {
		t.Fatal("normalization must assign a new pointer")
	}
	if got := (CreateArticleRequest{}).Validate(); len(got) != 0 {
		t.Fatalf("title is optional: %v", got)
	}
	long := strings.Repeat("a", MaxTitleLength+1)
	if got := (CreateArticleRequest{Title: &long}).Validate(); !reflect.DeepEqual(got, []string{"title"}) {
		t.Fatalf("long title: %v", got)
	}
}

func TestOtherRequests(t *testing.T) {
	t.Parallel()
	int32p := func(value int32) *int32 { return &value }
	state := ArticleState("removed")
	key := common.PaginationKey("")
	for name, test := range map[string]struct {
		got  []string
		want []string
	}{
		"save":            {SaveArticleVersionRequest{}.Validate(), []string{"article_id", "revision"}},
		"slug":            {SetArticleSlugRequest{ArticleID: validID, Slug: "A"}.Validate(), []string{"slug"}},
		"publish":         {PublishArticleRequest{ArticleID: validID}.Validate(), []string{"revision"}},
		"unpublish":       {UnpublishArticleRequest{}.Validate(), []string{"article_id"}},
		"delete":          {DeleteArticleRequest{}.Validate(), []string{"article_id"}},
		"get mine":        {GetMyArticleRequest{}.Validate(), []string{"article_id"}},
		"versions":        {ListArticleVersionsRequest{}.Validate(), []string{"article_id"}},
		"version":         {GetArticleVersionRequest{ArticleID: validID}.Validate(), []string{"version"}},
		"list":            {ListMyArticlesRequest{State: &state, PaginationKey: &key, Limit: int32p(51)}.Validate(), []string{"state", "pagination_key", "limit"}},
		"list zero":       {ListMyArticlesRequest{Limit: int32p(0)}.Validate(), []string{"limit"}},
		"list max":        {ListMyArticlesRequest{Limit: int32p(MaxListLimit)}.Validate(), []string{}},
		"get":             {GetArticleRequest{Owner: "BAD address", Slug: "Bad"}.Validate(), []string{"owner", "slug"}},
		"upload":          {UploadImageRequest{ContentType: "image/gif"}.Validate(), []string{"content_type", "body"}},
		"upload at limit": {UploadImageRequest{ContentType: ImagePNG, Body: make([]byte, MaxImageBytes)}.Validate(), []string{}},
		"upload too big":  {UploadImageRequest{ContentType: ImageJPEG, Body: make([]byte, MaxImageBytes+1)}.Validate(), []string{"body"}},
		"mesh":            {MeshGetArticleRequest{}.Validate(), []string{"owner_hub_user_did", "viewer_hub_user_did", "viewer_handle", "slug"}},
	} {
		if !reflect.DeepEqual(test.got, test.want) {
			t.Errorf("%s: %v, want %v", name, test.got, test.want)
		}
	}
	if got := (ListMyArticlesRequest{}).EffectiveLimit(); got != DefaultListLimit {
		t.Errorf("default limit: %d", got)
	}
}

func TestPostJSONByKind(t *testing.T) {
	t.Parallel()
	at := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	post := posts.Post{
		PostID: validID, Kind: posts.KindPost, Body: "words",
		Owner:     posts.PostOwner{Handle: hub.HubHandle("perso000-00000000001")},
		CreatedAt: at,
	}
	const counts = `"allow_replies":false,"reply_count":0,"quote_count":0,` +
		`"repeat_count":0,"revision":0,"edited":false,` +
		`"created_at":"2027-01-01T00:00:00Z","blocked_by_owner":false`
	const owner = `"owner":{"handle":"perso000-00000000001","display_name":""}`
	for _, kind := range []posts.PostKind{posts.KindPost, posts.KindQuote} {
		post.Kind = kind
		want := `{"post_id":"` + string(validID) + `",` + owner + `,"kind":"` +
			string(kind) + `","body":"words",` + counts + `,"viewer_repeated":false}`
		assertJSON(t, post, want)
	}
	post.Kind, post.Body = posts.KindArticle, ""
	post.Article = &posts.ArticleCard{
		Slug: "a", Title: "A", Excerpt: "text", Images: []ArticleImage{},
		ReadingMinutes: 1, UpdatedAt: at,
	}
	const card = `"article":{"slug":"a","title":"A","excerpt":"text",` +
		`"excerpt_truncated":false,"images":[],"reading_minutes":1,` +
		`"updated_at":"2027-01-01T00:00:00Z"}`
	head := `{"post_id":"` + string(validID) + `",` + owner +
		`,"kind":"article",` + card + `,` + counts
	assertJSON(t, post, head+`,"viewer_repeated":false}`)
	assertJSON(t, post.Embedded(), head+`}`)
}

func assertJSON(t *testing.T, value any, want string) {
	t.Helper()
	got, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("JSON:\n got %s\nwant %s", got, want)
	}
}
