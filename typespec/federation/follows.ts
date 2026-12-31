import {
  type CountryShardID,
  isCountryShardID,
} from "../directory/directory.ts";
import { isPostID, type PostID } from "../hub/posts/posts.ts";
import type { HubHandle, HubUserDID } from "../hub/types.ts";
import { isHubHandle, isHubUserDID } from "../hub/types.ts";
import type { CommandKind } from "./commands.ts";
import type { AggregateType, EventKind } from "./events.ts";

/**
 * The command the follower's home tenant sends to the followed user's tenant
 * (PST-FOL-002). Its authority principal is the followed user and its
 * aggregate id is the follower's DID.
 */
export const HubFollowSetKind: CommandKind = "hub-follow-set";

/** Versions hub-follow-ended by follow_seq; the aggregate id is the follower's DID. */
export const AggregateHubFollow: AggregateType = "hub_follow";

/**
 * Versions hub-relationship-changed by the relationship row's version; the
 * aggregate id is the blocker's DID.
 */
export const AggregateHubRelationship: AggregateType = "hub_relationship";

/** The most posts a follow answers (PST-FOL-005). */
export const maxFollowBackfillPosts = 20;

export interface HubFollowSetPayload {
  follower_hub_user_did: HubUserDID;
  follower_handle: HubHandle;
  follower_country_shard_id: CountryShardID;
  followee_hub_user_did: HubUserDID;
  /** The follower's copy follow_seq plus one. */
  follow_seq: number;
}

function isPositiveInteger(value: unknown): boolean {
  return Number.isSafeInteger(value) && (value as number) >= 1;
}

export function validateHubFollowSetPayload(
  payload: HubFollowSetPayload,
): string[] {
  const fields: string[] = [];
  if (!isHubUserDID(payload.follower_hub_user_did))
    fields.push("follower_hub_user_did");
  if (!isHubHandle(payload.follower_handle)) fields.push("follower_handle");
  if (!isCountryShardID(payload.follower_country_shard_id))
    fields.push("follower_country_shard_id");
  if (!isHubUserDID(payload.followee_hub_user_did))
    fields.push("followee_hub_user_did");
  if (!isPositiveInteger(payload.follow_seq)) fields.push("follow_seq");
  return fields;
}

export interface HubFollowBackfillPost {
  post_id: PostID;
  created_at: string;
}

export interface HubFollowSetResult {
  following: boolean;
  posts: HubFollowBackfillPost[];
  /** The followed user's follower_seq for the follower after the command. */
  follower_seq: number;
}

export function validateHubFollowSetResult(
  result: HubFollowSetResult,
): string[] {
  const fields: string[] = [];
  const valid =
    Array.isArray(result.posts) &&
    result.posts.length <= maxFollowBackfillPosts &&
    result.posts.every(
      (post) =>
        isPostID(post.post_id) &&
        typeof post.created_at === "string" &&
        !Number.isNaN(Date.parse(post.created_at)),
    );
  if (!valid) fields.push("posts");
  if (!Number.isSafeInteger(result.follower_seq) || result.follower_seq < 0)
    fields.push("follower_seq");
  return fields;
}

/**
 * The event the follower's tenant enqueues for the followed user's tenant
 * after an unfollow (PST-FOL-009).
 */
export const HubFollowEndedKind: EventKind = "hub-follow-ended";

export interface HubFollowEndedPayload {
  /** The origin: the follower. */
  follower_hub_user_did: HubUserDID;
  followee_hub_user_did: HubUserDID;
  follow_seq: number;
}

export function validateHubFollowEndedPayload(
  payload: HubFollowEndedPayload,
): string[] {
  const fields: string[] = [];
  if (!isHubUserDID(payload.follower_hub_user_did))
    fields.push("follower_hub_user_did");
  if (!isHubUserDID(payload.followee_hub_user_did))
    fields.push("followee_hub_user_did");
  if (!isPositiveInteger(payload.follow_seq)) fields.push("follow_seq");
  return fields;
}

/**
 * The event the blocker's tenant enqueues for the other user's tenant after a
 * block or unblock (PST-REL-006).
 */
export const HubRelationshipChangedKind: EventKind = "hub-relationship-changed";

export interface HubRelationshipChangedPayload {
  /** The origin: the blocker. */
  owner_hub_user_did: HubUserDID;
  owner_handle: HubHandle;
  owner_country_shard_id: CountryShardID;
  remote_hub_user_did: HubUserDID;
  blocked: boolean;
  /** The owner's follower_seq for the other user when the event was made. */
  follower_seq: number;
}

export function validateHubRelationshipChangedPayload(
  payload: HubRelationshipChangedPayload,
): string[] {
  const fields: string[] = [];
  if (!isHubUserDID(payload.owner_hub_user_did))
    fields.push("owner_hub_user_did");
  if (!isHubHandle(payload.owner_handle)) fields.push("owner_handle");
  if (!isCountryShardID(payload.owner_country_shard_id))
    fields.push("owner_country_shard_id");
  if (!isHubUserDID(payload.remote_hub_user_did))
    fields.push("remote_hub_user_did");
  if (!Number.isSafeInteger(payload.follower_seq) || payload.follower_seq < 0)
    fields.push("follower_seq");
  return fields;
}

/**
 * The event the author's tenant enqueues for each follower's tenant after a
 * new post or quote (PST-TL-004).
 */
export const HubTimelinePostAddedKind: EventKind = "hub-timeline-post-added";

/** The original post a Repeat shows (PST-RPT-009). */
export interface HubTimelineRepeatOf {
  owner_hub_user_did: HubUserDID;
  owner_handle: HubHandle;
  owner_country_shard_id: CountryShardID;
  post_id: PostID;
}

export interface HubTimelinePostAddedPayload {
  /** The origin: the author. */
  author_hub_user_did: HubUserDID;
  author_handle: HubHandle;
  author_country_shard_id: CountryShardID;
  post_id: PostID;
  post_created_at: string;
  /** Set when the post is a Repeat: `post_id` and `post_created_at` are the
   * Repeat's, the author is the repeater, and this names the original
   * (PST-RPT-009). */
  repeat_of?: HubTimelineRepeatOf;
}

export function validateHubTimelinePostAddedPayload(
  payload: HubTimelinePostAddedPayload,
): string[] {
  const fields: string[] = [];
  if (!isHubUserDID(payload.author_hub_user_did))
    fields.push("author_hub_user_did");
  if (!isHubHandle(payload.author_handle)) fields.push("author_handle");
  if (!isCountryShardID(payload.author_country_shard_id))
    fields.push("author_country_shard_id");
  if (!isPostID(payload.post_id)) fields.push("post_id");
  if (
    typeof payload.post_created_at !== "string" ||
    Number.isNaN(Date.parse(payload.post_created_at))
  )
    fields.push("post_created_at");
  const repeat = payload.repeat_of;
  if (repeat !== undefined) {
    if (!isHubUserDID(repeat.owner_hub_user_did))
      fields.push("repeat_of.owner_hub_user_did");
    if (!isHubHandle(repeat.owner_handle))
      fields.push("repeat_of.owner_handle");
    if (!isCountryShardID(repeat.owner_country_shard_id))
      fields.push("repeat_of.owner_country_shard_id");
    if (!isPostID(repeat.post_id)) fields.push("repeat_of.post_id");
  }
  return fields;
}
