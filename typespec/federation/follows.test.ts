import assert from "node:assert/strict";
import test from "node:test";

import { isCommandKind } from "./commands.ts";
import { isAggregateType, isEventKind } from "./events.ts";
import {
  AggregateHubFollow,
  AggregateHubRelationship,
  HubFollowEndedKind,
  HubFollowSetKind,
  HubRelationshipChangedKind,
  HubTimelinePostAddedKind,
  maxFollowBackfillPosts,
  validateHubFollowEndedPayload,
  validateHubFollowSetPayload,
  validateHubFollowSetResult,
  validateHubRelationshipChangedPayload,
  validateHubTimelinePostAddedPayload,
} from "./follows.ts";

const did = "01987aef-1234-7abc-8abc-123456789abc";
const postID = "0123456789abcdefghij0123456789abcdefghij";

test("follow kinds are command, event, and aggregate names", () => {
  assert.equal(isCommandKind(HubFollowSetKind), true);
  assert.equal(HubFollowSetKind, "hub-follow-set");
  assert.equal(isEventKind(HubFollowEndedKind), true);
  assert.equal(isEventKind(HubRelationshipChangedKind), true);
  assert.equal(HubTimelinePostAddedKind, "hub-timeline-post-added");
  assert.equal(isAggregateType(AggregateHubFollow), true);
  assert.equal(AggregateHubRelationship, "hub_relationship");
});

test("follow set payload and result validate", () => {
  const valid = {
    follower_hub_user_did: did,
    follower_handle: "abcde000-123456789ab",
    follower_country_shard_id: 101,
    followee_hub_user_did: did,
    follow_seq: 1,
  };
  assert.deepEqual(validateHubFollowSetPayload(valid), []);
  assert.deepEqual(validateHubFollowSetPayload({ ...valid, follow_seq: 0 }), [
    "follow_seq",
  ]);
  const post = { post_id: postID, created_at: "2026-01-02T03:04:05Z" };
  assert.deepEqual(
    validateHubFollowSetResult({
      following: true,
      posts: [post],
      follower_seq: 1,
    }),
    [],
  );
  assert.deepEqual(
    validateHubFollowSetResult({
      following: false,
      posts: [post],
      follower_seq: -1,
    }),
    ["follower_seq"],
  );
  assert.deepEqual(
    validateHubFollowSetResult({
      following: true,
      posts: Array(maxFollowBackfillPosts + 1).fill(post),
      follower_seq: 0,
    }),
    ["posts"],
  );
});

test("follow ended and relationship payloads validate", () => {
  assert.deepEqual(
    validateHubFollowEndedPayload({
      follower_hub_user_did: did,
      followee_hub_user_did: did,
      follow_seq: 2,
    }),
    [],
  );
  assert.deepEqual(
    validateHubFollowEndedPayload({
      follower_hub_user_did: "x",
      followee_hub_user_did: did,
      follow_seq: 2,
    }),
    ["follower_hub_user_did"],
  );
  assert.deepEqual(
    validateHubRelationshipChangedPayload({
      owner_hub_user_did: did,
      owner_handle: "abcde000-123456789ab",
      owner_country_shard_id: 102,
      remote_hub_user_did: did,
      blocked: true,
      follower_seq: 3,
    }),
    [],
  );
  assert.deepEqual(
    validateHubRelationshipChangedPayload({
      owner_hub_user_did: did,
      owner_handle: "abcde000-123456789ab",
      owner_country_shard_id: 102,
      remote_hub_user_did: did,
      blocked: false,
      follower_seq: -1,
    }),
    ["follower_seq"],
  );
});

test("timeline post added payload validates", () => {
  const valid = {
    author_hub_user_did: did,
    author_handle: "abcde000-123456789ab",
    author_country_shard_id: 101,
    post_id: postID,
    post_created_at: "2026-01-02T03:04:05Z",
  };
  assert.deepEqual(validateHubTimelinePostAddedPayload(valid), []);
  assert.deepEqual(
    validateHubTimelinePostAddedPayload({
      ...valid,
      post_id: "x",
      post_created_at: "nope",
    }),
    ["post_id", "post_created_at"],
  );
  const repeat_of = {
    owner_hub_user_did: did,
    owner_handle: "abcde000-123456789ab",
    owner_country_shard_id: 103,
    post_id: postID,
  };
  assert.deepEqual(
    validateHubTimelinePostAddedPayload({ ...valid, repeat_of }),
    [],
  );
  assert.deepEqual(
    validateHubTimelinePostAddedPayload({
      ...valid,
      repeat_of: {
        owner_hub_user_did: "x",
        owner_handle: "x",
        owner_country_shard_id: 100,
        post_id: "x",
      },
    }),
    [
      "repeat_of.owner_hub_user_did",
      "repeat_of.owner_handle",
      "repeat_of.owner_country_shard_id",
      "repeat_of.post_id",
    ],
  );
});
