package federation

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"
)

const postID = hubposts.PostID("0123456789abcdefghij0123456789abcdefghij")

func validReply() HubPostReplyRegisterPayload {
	return HubPostReplyRegisterPayload{
		PostID: postID, ReplyID: postID,
		ReplierHubUserDID: "01987aef-1234-7abc-8abc-123456789abc",
		ReplierHandle:     "abcde000-123456789ab",
		Body:              "hello",
		CreatedAt:         time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
}

func TestPostKindsAreCommandAndEventKinds(t *testing.T) {
	t.Parallel()
	if !IsCommandKind(HubPostReplyRegisterKind) || HubPostReplyRegisterKind != "hub-post-reply-register" {
		t.Fatalf("command kind = %q", HubPostReplyRegisterKind)
	}
	events := map[EventKind]string{
		HubReplyEditedKind:    "hub-reply-edited",
		HubReplyRemovedKind:   "hub-reply-removed",
		HubPostRemovedKind:    "hub-post-removed",
		HubPostQuotedKind:     "hub-post-quoted",
		HubPostUnquotedKind:   "hub-post-unquoted",
		HubPostRepeatedKind:   "hub-post-repeated",
		HubPostUnrepeatedKind: "hub-post-unrepeated",
	}
	for kind, want := range events {
		if !IsEventKind(kind) || string(kind) != want {
			t.Errorf("event kind = %q, want %q", kind, want)
		}
	}
	for _, aggregate := range []AggregateType{AggregateHubReply, AggregateHubPost} {
		if !IsAggregateType(aggregate) {
			t.Errorf("aggregate type %q refused", aggregate)
		}
	}
	if AggregateHubReply != "hub_reply" || AggregateHubPost != "hub_post" {
		t.Fatal("aggregate type values")
	}
}

func TestHubPostReplyRegisterPayload(t *testing.T) {
	t.Parallel()
	payload := validReply()
	if got := payload.Validate(); len(got) != 0 {
		t.Fatalf("valid payload refused: %v", got)
	}
	parent := postID
	payload.ParentReplyID = &parent
	if got := payload.Validate(); len(got) != 0 {
		t.Fatalf("sub-reply refused: %v", got)
	}

	target := postID
	targeted := validReply()
	targeted.ReplyToReplyID = &target
	if got := targeted.Validate(); !reflect.DeepEqual(got, []string{"reply_to_reply_id"}) {
		t.Fatalf("target without parent: %v", got)
	}
	targeted.ParentReplyID = &parent
	if got := targeted.Validate(); len(got) != 0 {
		t.Fatalf("answer to a sub-reply refused: %v", got)
	}
	badTarget := hubposts.PostID("x")
	targeted.ReplyToReplyID = &badTarget
	if got := targeted.Validate(); !reflect.DeepEqual(got, []string{"reply_to_reply_id"}) {
		t.Fatalf("bad target: %v", got)
	}

	padded := validReply()
	padded.Body = "  hello  "
	original := padded
	copyPayload := padded
	copyPayload.Normalize()
	if padded != original || copyPayload.Body != "hello" {
		t.Fatalf("normalize: %#v", copyPayload)
	}

	badParent := hubposts.PostID("x")
	bad := HubPostReplyRegisterPayload{ParentReplyID: &badParent, Body: strings.Repeat("a", 513)}
	want := []string{
		"post_id", "reply_id", "parent_reply_id", "replier_hub_user_did",
		"replier_handle", "body", "created_at",
	}
	if got := bad.Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("bad payload: %v", got)
	}
}

func TestReplyAndPostEventPayloads(t *testing.T) {
	t.Parallel()
	did := hub.HubUserDID("01987aef-1234-7abc-8abc-123456789abc")
	if got := (HubReplyEditedPayload{PostID: postID, ReplyID: postID, Body: "a", Revision: 2, AuthorHubUserDID: did}).Validate(); len(got) != 0 {
		t.Fatalf("edited: %v", got)
	}
	got := HubReplyEditedPayload{Body: "a\x00"}.Validate()
	if !reflect.DeepEqual(got, []string{"post_id", "reply_id", "body", "revision", "author_hub_user_did"}) {
		t.Fatalf("bad edited: %v", got)
	}
	if got := (HubReplyRemovedPayload{PostID: postID, ReplyID: postID, AuthorHubUserDID: did}).Validate(); len(got) != 0 {
		t.Fatalf("removed: %v", got)
	}
	if got := (HubReplyRemovedPayload{}).Validate(); !reflect.DeepEqual(got, []string{"post_id", "reply_id", "author_hub_user_did"}) {
		t.Fatalf("bad removed: %v", got)
	}
	if got := (HubPostRemovedPayload{PostID: postID, OwnerHubUserDID: did}).Validate(); len(got) != 0 {
		t.Fatalf("post removed: %v", got)
	}
	if got := (HubPostRemovedPayload{}).Validate(); !reflect.DeepEqual(got, []string{"post_id", "owner_hub_user_did"}) {
		t.Fatalf("bad post removed: %v", got)
	}
}

func TestHubPostQuoteEventPayloads(t *testing.T) {
	t.Parallel()
	quoted := HubPostQuotedPayload{
		TargetPostID: postID, QuotePostID: postID,
		QuoterHubUserDID: "01987aef-1234-7abc-8abc-123456789abc",
		QuoterHandle:     "abcde000-123456789ab",
		CreatedAt:        time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	if got := quoted.Validate(); len(got) != 0 {
		t.Fatalf("valid quoted refused: %v", got)
	}
	want := []string{
		"target_post_id", "quote_post_id", "quoter_hub_user_did",
		"quoter_handle", "created_at",
	}
	if got := (HubPostQuotedPayload{}).Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("empty quoted: %v", got)
	}

	unquoted := HubPostUnquotedPayload{
		TargetPostID: postID, QuotePostID: postID,
		QuoterHubUserDID: quoted.QuoterHubUserDID,
	}
	if got := unquoted.Validate(); len(got) != 0 {
		t.Fatalf("valid unquoted refused: %v", got)
	}
	want = []string{"target_post_id", "quote_post_id", "quoter_hub_user_did"}
	if got := (HubPostUnquotedPayload{}).Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("empty unquoted: %v", got)
	}
}

func TestRepeatEventPayloads(t *testing.T) {
	t.Parallel()
	repeated := HubPostRepeatedPayload{
		OriginalPostID: postID, RepeatPostID: postID,
		RepeaterHubUserDID: "01987aef-1234-7abc-8abc-123456789abc",
		RepeaterHandle:     "abcde000-123456789ab",
		CreatedAt:          time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	if got := repeated.Validate(); len(got) != 0 {
		t.Fatalf("valid repeated refused: %v", got)
	}
	want := []string{
		"original_post_id", "repeat_post_id", "repeater_hub_user_did",
		"repeater_handle", "created_at",
	}
	if got := (HubPostRepeatedPayload{}).Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("empty repeated: %v", got)
	}

	unrepeated := HubPostUnrepeatedPayload{
		OriginalPostID: postID, RepeatPostID: postID,
		RepeaterHubUserDID: repeated.RepeaterHubUserDID,
	}
	if got := unrepeated.Validate(); len(got) != 0 {
		t.Fatalf("valid unrepeated refused: %v", got)
	}
	want = []string{"original_post_id", "repeat_post_id", "repeater_hub_user_did"}
	if got := (HubPostUnrepeatedPayload{}).Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("empty unrepeated: %v", got)
	}
}

// ART-RET-002: a result that does not say on_article is not read as false.
func TestReplyRegisterResultNeedsOnArticle(t *testing.T) {
	t.Parallel()
	var result HubPostReplyRegisterResult
	if err := json.Unmarshal(
		[]byte(`{"reply_id":"x","created_at":"2027-01-01T00:00:00Z"}`),
		&result); err == nil {
		t.Fatal("a result without on_article was read")
	}
	if err := json.Unmarshal(
		[]byte(`{"reply_id":"x","created_at":"2027-01-01T00:00:00Z",`+
			`"on_article":true}`), &result); err != nil {
		t.Fatal(err)
	}
	if !result.OnArticle || result.ReplyID != "x" {
		t.Fatalf("result = %+v", result)
	}
}
