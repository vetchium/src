package federation

import (
	"time"

	"github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"
)

// HubFollowSetKind is the command the follower's home tenant sends to the
// followed user's tenant (PST-FOL-002). Its authority principal is the
// followed user and its aggregate id is the follower's DID.
const HubFollowSetKind CommandKind = "hub-follow-set"

// AggregateHubFollow versions hub-follow-ended events by the follow_seq. Its
// aggregate id is the follower's DID.
const AggregateHubFollow AggregateType = "hub_follow"

// AggregateHubRelationship versions hub-relationship-changed events by the
// relationship row's version. Its aggregate id is the blocker's DID.
const AggregateHubRelationship AggregateType = "hub_relationship"

type HubFollowSetPayload struct {
	FollowerHubUserDID     hub.HubUserDID           `json:"follower_hub_user_did"`
	FollowerHandle         hub.HubHandle            `json:"follower_handle"`
	FollowerCountryShardID directory.CountryShardID `json:"follower_country_shard_id"`
	FolloweeHubUserDID     hub.HubUserDID           `json:"followee_hub_user_did"`
	// FollowSeq is the follower's copy follow_seq plus one.
	FollowSeq int64 `json:"follow_seq"`
}

func (p HubFollowSetPayload) Validate() []string {
	fields := []string{}
	if !hub.IsHubUserDID(p.FollowerHubUserDID) {
		fields = append(fields, "follower_hub_user_did")
	}
	if !hub.IsHubHandle(p.FollowerHandle) {
		fields = append(fields, "follower_handle")
	}
	if !directory.IsCountryShardID(p.FollowerCountryShardID) {
		fields = append(fields, "follower_country_shard_id")
	}
	if !hub.IsHubUserDID(p.FolloweeHubUserDID) {
		fields = append(fields, "followee_hub_user_did")
	}
	if p.FollowSeq < 1 {
		fields = append(fields, "follow_seq")
	}
	return fields
}

// MaxFollowBackfillPosts is the most posts a follow answers (PST-FOL-005).
const MaxFollowBackfillPosts = 20

type HubFollowBackfillPost struct {
	PostID    hubposts.PostID `json:"post_id"`
	CreatedAt time.Time       `json:"created_at"`
}

// HubFollowSetResult is the stored `200` body of a successful hub-follow-set:
// the followed user's latest live posts and quote posts, newest first.
type HubFollowSetResult struct {
	Following bool                    `json:"following"`
	Posts     []HubFollowBackfillPost `json:"posts"`
	// FollowerSeq is the followed user's follower_seq for the follower after
	// the command (PST-FOL-005).
	FollowerSeq int64 `json:"follower_seq"`
}

func (r HubFollowSetResult) Validate() []string {
	fields := []string{}
	if r.Posts == nil || len(r.Posts) > MaxFollowBackfillPosts {
		fields = append(fields, "posts")
	} else {
		for _, post := range r.Posts {
			if !hubposts.IsPostID(post.PostID) || post.CreatedAt.IsZero() {
				fields = append(fields, "posts")
				break
			}
		}
	}
	if r.FollowerSeq < 0 {
		fields = append(fields, "follower_seq")
	}
	return fields
}

// HubFollowEndedKind is the event the follower's tenant enqueues for the
// followed user's tenant after an unfollow (PST-FOL-009). Aggregate type
// AggregateHubFollow, aggregate id the follower's DID, version follow_seq.
const HubFollowEndedKind EventKind = "hub-follow-ended"

type HubFollowEndedPayload struct {
	// FollowerHubUserDID is the event's origin: the follower.
	FollowerHubUserDID hub.HubUserDID `json:"follower_hub_user_did"`
	FolloweeHubUserDID hub.HubUserDID `json:"followee_hub_user_did"`
	FollowSeq          int64          `json:"follow_seq"`
}

func (p HubFollowEndedPayload) Validate() []string {
	fields := []string{}
	if !hub.IsHubUserDID(p.FollowerHubUserDID) {
		fields = append(fields, "follower_hub_user_did")
	}
	if !hub.IsHubUserDID(p.FolloweeHubUserDID) {
		fields = append(fields, "followee_hub_user_did")
	}
	if p.FollowSeq < 1 {
		fields = append(fields, "follow_seq")
	}
	return fields
}

// HubRelationshipChangedKind is the event the blocker's tenant enqueues for
// the other user's tenant after a block or unblock (PST-REL-006). Aggregate
// type AggregateHubRelationship, aggregate id the blocker's DID, version the
// relationship row's version.
const HubRelationshipChangedKind EventKind = "hub-relationship-changed"

type HubRelationshipChangedPayload struct {
	// OwnerHubUserDID is the event's origin: the blocker.
	OwnerHubUserDID     hub.HubUserDID           `json:"owner_hub_user_did"`
	OwnerHandle         hub.HubHandle            `json:"owner_handle"`
	OwnerCountryShardID directory.CountryShardID `json:"owner_country_shard_id"`
	RemoteHubUserDID    hub.HubUserDID           `json:"remote_hub_user_did"`
	Blocked             bool                     `json:"blocked"`
	// FollowerSeq is the owner's follower_seq for the other user when the
	// event is made. A receiver whose copy is not newer than FollowerSeq
	// converges on "not a follower" when a newer unblock overtakes an older
	// event (PST-REL-006).
	FollowerSeq int64 `json:"follower_seq"`
}

func (p HubRelationshipChangedPayload) Validate() []string {
	fields := []string{}
	if !hub.IsHubUserDID(p.OwnerHubUserDID) {
		fields = append(fields, "owner_hub_user_did")
	}
	if !hub.IsHubHandle(p.OwnerHandle) {
		fields = append(fields, "owner_handle")
	}
	if !directory.IsCountryShardID(p.OwnerCountryShardID) {
		fields = append(fields, "owner_country_shard_id")
	}
	if !hub.IsHubUserDID(p.RemoteHubUserDID) {
		fields = append(fields, "remote_hub_user_did")
	}
	if p.FollowerSeq < 0 {
		fields = append(fields, "follower_seq")
	}
	return fields
}

// HubTimelinePostAddedKind is the event the author's tenant enqueues for each
// follower's tenant after a new post or quote (PST-TL-004). Aggregate type
// AggregateHubPost, aggregate id the post ID, version the post's version.
const HubTimelinePostAddedKind EventKind = "hub-timeline-post-added"

// HubTimelineRepeatOf names the original post of a Repeat (PST-RPT-009).
type HubTimelineRepeatOf struct {
	OwnerHubUserDID     hub.HubUserDID           `json:"owner_hub_user_did"`
	OwnerHandle         hub.HubHandle            `json:"owner_handle"`
	OwnerCountryShardID directory.CountryShardID `json:"owner_country_shard_id"`
	PostID              hubposts.PostID          `json:"post_id"`
}

func (r HubTimelineRepeatOf) validate() []string {
	fields := []string{}
	if !hub.IsHubUserDID(r.OwnerHubUserDID) {
		fields = append(fields, "repeat_of.owner_hub_user_did")
	}
	if !hub.IsHubHandle(r.OwnerHandle) {
		fields = append(fields, "repeat_of.owner_handle")
	}
	if !directory.IsCountryShardID(r.OwnerCountryShardID) {
		fields = append(fields, "repeat_of.owner_country_shard_id")
	}
	if !hubposts.IsPostID(r.PostID) {
		fields = append(fields, "repeat_of.post_id")
	}
	return fields
}

type HubTimelinePostAddedPayload struct {
	// AuthorHubUserDID is the event's origin: the author.
	AuthorHubUserDID     hub.HubUserDID           `json:"author_hub_user_did"`
	AuthorHandle         hub.HubHandle            `json:"author_handle"`
	AuthorCountryShardID directory.CountryShardID `json:"author_country_shard_id"`
	PostID               hubposts.PostID          `json:"post_id"`
	PostCreatedAt        time.Time                `json:"post_created_at"`
	// RepeatOf is set when the post is a Repeat: PostID and PostCreatedAt are
	// the Repeat's, the author is the repeater, and RepeatOf names the
	// original (PST-RPT-009).
	RepeatOf *HubTimelineRepeatOf `json:"repeat_of,omitempty"`
}

func (p HubTimelinePostAddedPayload) Validate() []string {
	fields := []string{}
	if !hub.IsHubUserDID(p.AuthorHubUserDID) {
		fields = append(fields, "author_hub_user_did")
	}
	if !hub.IsHubHandle(p.AuthorHandle) {
		fields = append(fields, "author_handle")
	}
	if !directory.IsCountryShardID(p.AuthorCountryShardID) {
		fields = append(fields, "author_country_shard_id")
	}
	if !hubposts.IsPostID(p.PostID) {
		fields = append(fields, "post_id")
	}
	if p.PostCreatedAt.IsZero() {
		fields = append(fields, "post_created_at")
	}
	if p.RepeatOf != nil {
		fields = append(fields, p.RepeatOf.validate()...)
	}
	return fields
}
