package posts

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub"
)

const validID = PostID("0123456789abcdefghij0123456789abcdefghij")

func TestIsPostID(t *testing.T) {
	t.Parallel()
	valid := []string{string(validID), strings.Repeat("0", 20) + strings.Repeat("z", 20)}
	invalid := []string{
		"",
		strings.Repeat("0", 39),
		strings.Repeat("0", 41),
		// w to z are outside the XID alphabet.
		"w" + strings.Repeat("0", 39),
		strings.Repeat("0", 20) + strings.Repeat("A", 20),
		strings.Repeat("0", 20) + strings.Repeat("-", 20),
	}
	for _, value := range valid {
		if !IsPostID(PostID(value)) {
			t.Errorf("%q refused", value)
		}
	}
	for _, value := range invalid {
		if IsPostID(PostID(value)) {
			t.Errorf("%q accepted", value)
		}
	}
}

func TestBodyLimit(t *testing.T) {
	t.Parallel()
	for _, character := range []string{"a", "é", "日", "😀"} {
		ok := CreatePostRequest{Body: strings.Repeat(character, MaxBodyLength)}
		if got := ok.Validate(); len(got) != 0 {
			t.Errorf("512 of %q refused: %v", character, got)
		}
		tooLong := CreatePostRequest{Body: strings.Repeat(character, MaxBodyLength+1)}
		if got := tooLong.Validate(); !reflect.DeepEqual(got, []string{"body"}) {
			t.Errorf("513 of %q: %v", character, got)
		}
	}
	for _, body := range []string{"", "a\x00b", "\x00"} {
		if got := (CreatePostRequest{Body: body}).Validate(); !reflect.DeepEqual(got, []string{"body"}) {
			t.Errorf("body %q: %v", body, got)
		}
	}
}

func TestCreatePostRequest(t *testing.T) {
	t.Parallel()
	request := CreatePostRequest{Body: "  line one\nline two  "}
	original := request
	copyRequest := request
	copyRequest.Normalize()
	if !reflect.DeepEqual(request, original) {
		t.Fatal("normalizing a copy changed the original")
	}
	if copyRequest.Body != "line one\nline two" || len(copyRequest.Validate()) != 0 {
		t.Fatalf("valid request rejected: %#v", copyRequest)
	}
	blank := CreatePostRequest{Body: " \n\t "}
	blank.Normalize()
	if got := blank.Validate(); !reflect.DeepEqual(got, []string{"body"}) {
		t.Fatalf("blank body: %v", got)
	}
	// 512 code points plus surrounding whitespace is valid after trimming.
	padded := CreatePostRequest{Body: " " + strings.Repeat("é", MaxBodyLength) + " "}
	padded.Normalize()
	if got := padded.Validate(); len(got) != 0 {
		t.Fatalf("padded body: %v", got)
	}
	closed := false
	if got := (CreatePostRequest{Body: "a", AllowReplies: &closed}).Validate(); len(got) != 0 {
		t.Fatalf("allow_replies refused: %v", got)
	}
	if got := (CreatePostRequest{Body: "a"}).Validate(); len(got) != 0 {
		t.Fatalf("allow_replies is optional: %v", got)
	}
}

func tagCases(t *testing.T, validate func([]common.OpeningTagOID) []string) {
	t.Helper()
	for _, tags := range [][]common.OpeningTagOID{
		nil, {}, {"golang"}, {"golang", "rust", "artificial-intelligence"},
	} {
		if got := validate(tags); len(got) != 0 {
			t.Errorf("tags %v refused: %v", tags, got)
		}
	}
	for name, test := range map[string]struct {
		tags []common.OpeningTagOID
		want []string
	}{
		"four":      {[]common.OpeningTagOID{"a1", "b1", "c1", "d1"}, []string{"tags"}},
		"repeat":    {[]common.OpeningTagOID{"golang", "rust", "golang"}, []string{"tags.2"}},
		"malformed": {[]common.OpeningTagOID{"golang", "Not Valid"}, []string{"tags.1"}},
		"short":     {[]common.OpeningTagOID{"x"}, []string{"tags.0"}},
	} {
		if got := validate(test.tags); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
}

func TestPostTags(t *testing.T) {
	t.Parallel()
	tagCases(t, func(tags []common.OpeningTagOID) []string {
		return CreatePostRequest{Body: "a", Tags: tags}.Validate()
	})
	tagCases(t, func(tags []common.OpeningTagOID) []string {
		return EditPostRequest{PostID: validID, Body: "a", Revision: 1, Tags: tags}.Validate()
	})
}

func TestEditPostRequest(t *testing.T) {
	t.Parallel()
	request := EditPostRequest{PostID: validID, Body: "  new  ", Revision: 1}
	original := request
	copyRequest := request
	copyRequest.Normalize()
	if !reflect.DeepEqual(request, original) || copyRequest.Body != "new" {
		t.Fatalf("normalize: %#v %#v", request, copyRequest)
	}
	if got := copyRequest.Validate(); len(got) != 0 {
		t.Fatalf("valid request refused: %v", got)
	}
	bad := EditPostRequest{PostID: "x", Body: "a\x00", Revision: 0}
	if got := bad.Validate(); !reflect.DeepEqual(got, []string{"post_id", "body", "revision"}) {
		t.Fatalf("bad request: %v", got)
	}
}

func TestRemoveAndSetRepliesRequests(t *testing.T) {
	t.Parallel()
	if got := (RemovePostRequest{PostID: validID}).Validate(); len(got) != 0 {
		t.Fatalf("remove: %v", got)
	}
	if got := (RemovePostRequest{}).Validate(); !reflect.DeepEqual(got, []string{"post_id"}) {
		t.Fatalf("remove: %v", got)
	}
	ok := SetPostRepliesRequest{PostID: validID, AllowReplies: false}
	if got := ok.Validate(); len(got) != 0 {
		t.Fatalf("set-replies: %v", got)
	}
	if got := (SetPostRepliesRequest{}).Validate(); !reflect.DeepEqual(got, []string{"post_id"}) {
		t.Fatalf("set-replies: %v", got)
	}
}

func TestListAndGetRequests(t *testing.T) {
	t.Parallel()
	owner := "  abcde000-123456789ab  "
	request := ListPostsRequest{Owner: "  abcde000-123456789ab  "}
	original := request
	copyRequest := request
	copyRequest.Normalize()
	if request != original || string(copyRequest.Owner) != strings.TrimSpace(owner) {
		t.Fatalf("normalize: %#v", copyRequest)
	}
	if got := copyRequest.Validate(); len(got) != 0 {
		t.Fatalf("valid list refused: %v", got)
	}
	if copyRequest.EffectiveLimit() != DefaultLimit {
		t.Fatal("default limit")
	}
	for limit, ok := range map[int32]bool{0: false, 51: false, 1: true, 50: true} {
		limit := limit
		got := ListPostsRequest{Owner: "abcde000-123456789ab", Limit: &limit}.Validate()
		want := []string{"limit"}
		if ok {
			want = []string{}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("limit %d: %v", limit, got)
		}
	}
	key := common.PaginationKey("")
	got := ListPostsRequest{Owner: "BAD address", PaginationKey: &key}.Validate()
	if !reflect.DeepEqual(got, []string{"owner", "pagination_key"}) {
		t.Fatalf("bad list: %v", got)
	}
	article, other := KindArticle, KindPost
	filtered := ListPostsRequest{Owner: "abcde000-123456789ab", Kind: &article}
	if got := filtered.Validate(); len(got) != 0 {
		t.Fatalf("article filter: %v", got)
	}
	filtered.Kind = &other
	if got := filtered.Validate(); !reflect.DeepEqual(got, []string{"kind"}) {
		t.Fatalf("post filter: %v", got)
	}
	mesh := MeshListPostsRequest{
		OwnerHubUserDID:  "01987aef-1234-7abc-8abc-123456789abc",
		ViewerHubUserDID: "01987aef-1234-7abc-8abc-123456789abc",
		ViewerHandle:     "abcde000-123456789ab", Kind: &other,
	}
	if got := mesh.Validate(); !reflect.DeepEqual(got, []string{"kind"}) {
		t.Fatalf("mesh post filter: %v", got)
	}
	if got := (GetPostRequest{Owner: "abcde000-123456789ab", PostID: validID}).Validate(); len(got) != 0 {
		t.Fatalf("get: %v", got)
	}
	if got := (GetPostRequest{Owner: "api", PostID: "x"}).Validate(); !reflect.DeepEqual(got, []string{"owner", "post_id"}) {
		t.Fatalf("bad get: %v", got)
	}
}

func TestMeshRequests(t *testing.T) {
	t.Parallel()
	did := hub.HubUserDID("01987aef-1234-7abc-8abc-123456789abc")
	handle := hub.HubHandle("abcde000-123456789ab")
	list := MeshListPostsRequest{OwnerHubUserDID: did, ViewerHubUserDID: did, ViewerHandle: handle}
	if got := list.Validate(); len(got) != 0 {
		t.Fatalf("list: %v", got)
	}
	bad := MeshListPostsRequest{}
	if got := bad.Validate(); !reflect.DeepEqual(got, []string{"owner_hub_user_did", "viewer_hub_user_did", "viewer_handle"}) {
		t.Fatalf("bad list: %v", got)
	}
	reference := MeshPostReference{OwnerHubUserDID: did, PostID: validID}
	many := MeshGetManyPostsRequest{ViewerHubUserDID: did, ViewerHandle: handle, Posts: []MeshPostReference{reference}}
	if got := many.Validate(); len(got) != 0 {
		t.Fatalf("get-many: %v", got)
	}
	many.Posts = make([]MeshPostReference, MaxGetMany+1)
	for index := range many.Posts {
		many.Posts[index] = reference
	}
	if got := many.Validate(); !reflect.DeepEqual(got, []string{"posts"}) {
		t.Fatalf("51 references: %v", got)
	}
	many.Posts = nil
	if got := many.Validate(); !reflect.DeepEqual(got, []string{"posts"}) {
		t.Fatalf("no references: %v", got)
	}
	many.Posts = []MeshPostReference{{OwnerHubUserDID: did, PostID: "x"}}
	if got := many.Validate(); !reflect.DeepEqual(got, []string{"posts"}) {
		t.Fatalf("bad reference: %v", got)
	}
}

func TestMeshPostsOmitBlockState(t *testing.T) {
	t.Parallel()
	post, err := json.Marshal(MeshPost{Post: Post{BlockedByOwner: true}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(post), "blocked_by_owner") {
		t.Errorf("mesh post carries blocked_by_owner: %s", post)
	}
	reply, err := json.Marshal(MeshReply{Reply: Reply{BlockedByAuthor: true}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(reply), "blocked_by_author") {
		t.Errorf("mesh reply carries blocked_by_author: %s", reply)
	}
	plain, err := json.Marshal(Post{BlockedByOwner: true})
	if err != nil || !strings.Contains(string(plain), `"blocked_by_owner":true`) {
		t.Errorf("post lacks blocked_by_owner: %s %v", plain, err)
	}
}
