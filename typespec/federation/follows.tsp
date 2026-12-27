import "../directory/directory.tsp";
import "../hub/posts/posts.tsp";
import "../hub/types.tsp";
import "../problem/federation/commands.tsp";
import "../problem/hub/follows.tsp";

namespace Vetchium.Federation.Follows;

/**
 * The payload of the `hub-follow-set` command. Its initiator is the
 * follower's home tenant and its authority principal is the followed user.
 * Its aggregate id is the follower's DID (PST-FOL-002).
 */
model HubFollowSetPayload {
  follower_hub_user_did: Vetchium.Hub.HubUserDID;
  follower_handle: Vetchium.Hub.HubHandle;
  follower_country_shard_id: Vetchium.Directory.CountryShardID;
  followee_hub_user_did: Vetchium.Hub.HubUserDID;

  /** The follower's copy `follow_seq` plus one. */
  @minValue(1)
  follow_seq: int64;
}

model HubFollowBackfillPost {
  post_id: Vetchium.Hub.Posts.PostID;
  created_at: utcDateTime;
}

/**
 * The stored `200` result of `hub-follow-set`: the followed user's latest
 * live posts and quote posts, newest first (PST-FOL-005).
 */
model HubFollowSetResult {
  following: boolean;

  @maxItems(20)
  posts: HubFollowBackfillPost[];

  /**
   * The followed user's `follower_seq` for the follower after the command. A
   * follower whose copy was reaped sends a `follow_seq` at or below it and
   * gets `following` false; the follower raises its copy to this value and
   * follows again (PST-FOL-005, PST-FOL-006).
   */
  @minValue(0)
  follower_seq: int64;
}

/** The deterministic rejections of `hub-follow-set`: a follower the followed user blocks, and a follower the sending tenant does not home. */
alias HubFollowSetRejections =
  | Vetchium.Problem.HubFollowRefusedErrorResponse
  | Vetchium.Problem.FederationInitiatorMismatchErrorResponse;

/**
 * The payload of the `hub-follow-ended` event. Its origin is the follower's
 * tenant; the destination is the followed user. Aggregate type `hub_follow`,
 * aggregate id the follower's DID, version `follow_seq` (PST-FOL-009).
 */
model HubFollowEndedPayload {
  /** The origin: the follower, whom the sending tenant must home. */
  follower_hub_user_did: Vetchium.Hub.HubUserDID;

  followee_hub_user_did: Vetchium.Hub.HubUserDID;

  @minValue(1)
  follow_seq: int64;
}

/**
 * The payload of the `hub-relationship-changed` event. Its origin is the
 * blocker's tenant; the destination is the other user. Aggregate type
 * `hub_relationship`, aggregate id the blocker's DID, version the row's
 * `version` (PST-REL-006).
 */
model HubRelationshipChangedPayload {
  /** The origin: the blocker, whom the sending tenant must home. */
  owner_hub_user_did: Vetchium.Hub.HubUserDID;

  owner_handle: Vetchium.Hub.HubHandle;
  owner_country_shard_id: Vetchium.Directory.CountryShardID;
  remote_hub_user_did: Vetchium.Hub.HubUserDID;
  blocked: boolean;

  /** The owner's `follower_seq` for the other user when the event was made. */
  @minValue(0)
  follower_seq: int64;
}

/** The original post a Repeat shows (PST-RPT-009). */
model HubTimelineRepeatOf {
  owner_hub_user_did: Vetchium.Hub.HubUserDID;
  owner_handle: Vetchium.Hub.HubHandle;
  owner_country_shard_id: Vetchium.Directory.CountryShardID;
  post_id: Vetchium.Hub.Posts.PostID;
}

/**
 * The payload of the `hub-timeline-post-added` event. Its origin is the
 * author's tenant; the destination is one follower. Aggregate type
 * `hub_post`, aggregate id the post ID, version the post's `version`
 * (PST-TL-004).
 */
model HubTimelinePostAddedPayload {
  /** The origin: the author, whom the sending tenant must home. */
  author_hub_user_did: Vetchium.Hub.HubUserDID;

  author_handle: Vetchium.Hub.HubHandle;
  author_country_shard_id: Vetchium.Directory.CountryShardID;
  post_id: Vetchium.Hub.Posts.PostID;
  post_created_at: utcDateTime;

  /** Set when the post is a Repeat: `post_id` and `post_created_at` are the
   * Repeat's, the author is the repeater, and this names the original
   * (PST-RPT-009). */
  repeat_of?: HubTimelineRepeatOf;
}
