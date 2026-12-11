package posts

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRepeatPostRequest(t *testing.T) {
	t.Parallel()
	request := RepeatPostRequest{Owner: "  " + ownerAddress + "  ", PostID: validID}
	original := request
	normalized := request
	normalized.Normalize()
	if request != original || string(normalized.Owner) != ownerAddress ||
		len(normalized.Validate()) != 0 {
		t.Fatalf("normalize: %#v %v", normalized, normalized.Validate())
	}
	for name, test := range map[string]struct {
		request RepeatPostRequest
		want    []string
	}{
		"bad owner":     {RepeatPostRequest{Owner: "BAD address", PostID: validID}, []string{"owner"}},
		"missing owner": {RepeatPostRequest{PostID: validID}, []string{"owner"}},
		"malformed id":  {RepeatPostRequest{Owner: ownerAddress, PostID: "x"}, []string{"post_id"}},
		"missing id":    {RepeatPostRequest{Owner: ownerAddress}, []string{"post_id"}},
		"missing both":  {RepeatPostRequest{}, []string{"owner", "post_id"}},
		"uppercase id":  {RepeatPostRequest{Owner: ownerAddress, PostID: PostID(strings.ToUpper(string(validID)))}, []string{"post_id"}},
	} {
		if got := test.request.Validate(); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
}

func TestUndoRepeatRequest(t *testing.T) {
	t.Parallel()
	if got := (UndoRepeatRequest{PostID: validID}).Validate(); len(got) != 0 {
		t.Fatalf("valid refused: %v", got)
	}
	for _, id := range []PostID{"", "x", validID + "0"} {
		if got := (UndoRepeatRequest{PostID: id}).Validate(); !reflect.DeepEqual(got, []string{"post_id"}) {
			t.Errorf("post id %q: %v", id, got)
		}
	}
}

func TestRepeatWire(t *testing.T) {
	t.Parallel()
	data, err := json.Marshal(RepeatPostResponse{RepeatPostID: validID})
	if err != nil || string(data) != `{"repeat_post_id":"`+string(validID)+`"}` {
		t.Fatalf("response wire: %s %v", data, err)
	}
}

func TestMeshPostListItemDiscriminator(t *testing.T) {
	t.Parallel()
	post := MeshPost{Post: Post{PostID: validID}}
	repeat := MeshRepeatItem{RepeatPostID: validID, OriginalPostID: validID}
	for name, want := range map[string]struct {
		item  MeshPostListItem
		valid bool
	}{
		"post":                {MeshPostListItem{Type: MeshPostListItemPost, Post: &post}, true},
		"repeat":              {MeshPostListItem{Type: MeshPostListItemRepeat, Repeat: &repeat}, true},
		"post without post":   {MeshPostListItem{Type: MeshPostListItemPost}, false},
		"post with repeat":    {MeshPostListItem{Type: MeshPostListItemPost, Post: &post, Repeat: &repeat}, false},
		"repeat without item": {MeshPostListItem{Type: MeshPostListItemRepeat}, false},
		"repeat with post":    {MeshPostListItem{Type: MeshPostListItemRepeat, Post: &post, Repeat: &repeat}, false},
		"unknown":             {MeshPostListItem{Type: "x"}, false},
	} {
		if want.item.Valid() != want.valid {
			t.Errorf("%s: valid = %v", name, !want.valid)
		}
	}
}

func TestMeshPostOmitsViewerRepeatFields(t *testing.T) {
	t.Parallel()
	data, err := json.Marshal(MeshPost{Post: Post{
		ViewerRepeated: true,
		RepeatedBy:     &RepeatedBy{Handle: "abcde000-123456789ab"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"viewer_repeated", "repeated_by"} {
		if strings.Contains(string(data), field) {
			t.Errorf("mesh post carries %s: %s", field, data)
		}
	}
	if !strings.Contains(string(data), `"repeat_count":0`) {
		t.Errorf("mesh post lacks repeat_count: %s", data)
	}
}
