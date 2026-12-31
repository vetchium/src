package federation

import (
	"reflect"
	"testing"
	"time"

	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"
)

const followDID = hub.HubUserDID("01987aef-1234-7abc-8abc-123456789abc")

func TestFollowKinds(t *testing.T) {
	t.Parallel()
	if !IsCommandKind(HubFollowSetKind) || HubFollowSetKind != "hub-follow-set" {
		t.Fatalf("command kind = %q", HubFollowSetKind)
	}
	for kind, want := range map[EventKind]string{
		HubFollowEndedKind:         "hub-follow-ended",
		HubRelationshipChangedKind: "hub-relationship-changed",
		HubTimelinePostAddedKind:   "hub-timeline-post-added",
	} {
		if !IsEventKind(kind) || string(kind) != want {
			t.Errorf("event kind = %q, want %q", kind, want)
		}
	}
	for aggregate, want := range map[AggregateType]string{
		AggregateHubFollow:       "hub_follow",
		AggregateHubRelationship: "hub_relationship",
	} {
		if !IsAggregateType(aggregate) || string(aggregate) != want {
			t.Errorf("aggregate = %q, want %q", aggregate, want)
		}
	}
}

func TestFollowSetPayload(t *testing.T) {
	t.Parallel()
	valid := HubFollowSetPayload{
		FollowerHubUserDID: followDID, FollowerHandle: "abcde000-123456789ab",
		FollowerCountryShardID: 101, FolloweeHubUserDID: followDID, FollowSeq: 1,
	}
	if got := valid.Validate(); len(got) != 0 {
		t.Fatalf("valid payload rejected: %v", got)
	}
	want := []string{
		"follower_hub_user_did", "follower_handle", "follower_country_shard_id",
		"followee_hub_user_did", "follow_seq",
	}
	if got := (HubFollowSetPayload{}).Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("invalid fields: %v", got)
	}
}

func TestFollowSetResult(t *testing.T) {
	t.Parallel()
	post := HubFollowBackfillPost{
		PostID:    hubposts.PostID("0123456789abcdefghij0123456789abcdefghij"),
		CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	if got := (HubFollowSetResult{Following: true, Posts: []HubFollowBackfillPost{post}}).Validate(); len(got) != 0 {
		t.Fatalf("valid result rejected: %v", got)
	}
	negative := HubFollowSetResult{Posts: []HubFollowBackfillPost{post}, FollowerSeq: -1}
	if got := negative.Validate(); !reflect.DeepEqual(got, []string{"follower_seq"}) {
		t.Fatalf("negative follower_seq: %v", got)
	}
	tooMany := make([]HubFollowBackfillPost, MaxFollowBackfillPosts+1)
	for i := range tooMany {
		tooMany[i] = post
	}
	for name, result := range map[string]HubFollowSetResult{
		"nil posts": {},
		"too many":  {Posts: tooMany},
		"bad post":  {Posts: []HubFollowBackfillPost{{}}},
	} {
		if got := result.Validate(); !reflect.DeepEqual(got, []string{"posts"}) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestFollowEndedAndRelationshipPayloads(t *testing.T) {
	t.Parallel()
	ended := HubFollowEndedPayload{FollowerHubUserDID: followDID, FolloweeHubUserDID: followDID, FollowSeq: 2}
	if got := ended.Validate(); len(got) != 0 {
		t.Fatalf("valid ended rejected: %v", got)
	}
	want := []string{"follower_hub_user_did", "followee_hub_user_did", "follow_seq"}
	if got := (HubFollowEndedPayload{}).Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ended fields: %v", got)
	}
	changed := HubRelationshipChangedPayload{
		OwnerHubUserDID: followDID, OwnerHandle: "abcde000-123456789ab",
		OwnerCountryShardID: 102, RemoteHubUserDID: followDID, Blocked: true,
		FollowerSeq: 3,
	}
	if got := changed.Validate(); len(got) != 0 {
		t.Fatalf("valid changed rejected: %v", got)
	}
	want = []string{"owner_hub_user_did", "owner_handle", "owner_country_shard_id", "remote_hub_user_did"}
	if got := (HubRelationshipChangedPayload{}).Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("changed fields: %v", got)
	}
	changed.FollowerSeq = -1
	if got := changed.Validate(); !reflect.DeepEqual(got, []string{"follower_seq"}) {
		t.Fatalf("negative follower_seq: %v", got)
	}
}

func TestTimelinePostAddedPayload(t *testing.T) {
	t.Parallel()
	valid := HubTimelinePostAddedPayload{
		AuthorHubUserDID: followDID, AuthorHandle: "abcde000-123456789ab",
		AuthorCountryShardID: 101, PostID: "0123456789abcdefghij0123456789abcdefghij",
		PostCreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	if got := valid.Validate(); len(got) != 0 {
		t.Fatalf("valid payload rejected: %v", got)
	}
	want := []string{"author_hub_user_did", "author_handle", "author_country_shard_id", "post_id", "post_created_at"}
	if got := (HubTimelinePostAddedPayload{}).Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("fields: %v", got)
	}
	valid.RepeatOf = &HubTimelineRepeatOf{
		OwnerHubUserDID: followDID, OwnerHandle: "abcde000-123456789ab",
		OwnerCountryShardID: 103, PostID: valid.PostID,
	}
	if got := valid.Validate(); len(got) != 0 {
		t.Fatalf("valid repeat rejected: %v", got)
	}
	valid.RepeatOf = &HubTimelineRepeatOf{}
	want = []string{
		"repeat_of.owner_hub_user_did", "repeat_of.owner_handle",
		"repeat_of.owner_country_shard_id", "repeat_of.post_id",
	}
	if got := valid.Validate(); !reflect.DeepEqual(got, want) {
		t.Fatalf("repeat fields: %v", got)
	}
}
