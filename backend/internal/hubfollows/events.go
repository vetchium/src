package hubfollows

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/events"
	"backend/internal/hubreplies"
)

// RegisterEvents adds the follow and relationship event receivers to
// registry.
func RegisterEvents(registry *events.Registry) {
	registry.Register(federationspec.HubFollowEndedKind, applyFollowEnded,
		hubreplies.PayloadOrigin("follower_hub_user_did"))
	registry.Register(federationspec.HubRelationshipChangedKind,
		applyRelationshipChanged, hubreplies.PayloadOrigin("owner_hub_user_did"))
	registry.Register(federationspec.HubTimelinePostAddedKind,
		applyTimelinePostAdded, hubreplies.PayloadOrigin("author_hub_user_did"))
}

// TimelinePost names a new live post or quote for the fan-out events.
type TimelinePost struct {
	PostID    string
	Version   int64
	CreatedAt time.Time
	Author    User
	// RepeatOf is set for a Repeat: PostID is the Repeat's and Author is the
	// repeater (PST-RPT-009).
	RepeatOf *RepeatOf
}

// RepeatOf names the original post of a Repeat and its owner.
type RepeatOf struct {
	Owner  User
	PostID string
}

// EnqueueTimelinePost enqueues hub-timeline-post-added to each follower's
// tenant in the caller's transaction (PST-TL-004).
func EnqueueTimelinePost(
	ctx context.Context, q *sqlc.Queries, post TimelinePost, followers []pgtype.UUID,
) error {
	payload := federationspec.HubTimelinePostAddedPayload{
		AuthorHubUserDID: hub.HubUserDID(dbvalue.FormatUUID(post.Author.DID)),
		AuthorHandle:     hub.HubHandle(post.Author.Handle),
		AuthorTenantID:   directoryspec.TenantID(post.Author.TenantID),
		PostID:           hubposts.PostID(post.PostID),
		PostCreatedAt:    post.CreatedAt,
	}
	if post.RepeatOf != nil {
		payload.RepeatOf = &federationspec.HubTimelineRepeatOf{
			OwnerHubUserDID: hub.HubUserDID(dbvalue.FormatUUID(post.RepeatOf.Owner.DID)),
			OwnerHandle:     hub.HubHandle(post.RepeatOf.Owner.Handle),
			OwnerTenantID:   directoryspec.TenantID(post.RepeatOf.Owner.TenantID),
			PostID:          hubposts.PostID(post.RepeatOf.PostID),
		}
	}
	outgoing := make([]events.Outgoing, len(followers))
	for index, follower := range followers {
		outgoing[index] = events.Outgoing{
			Kind: federationspec.HubTimelinePostAddedKind,
			Destination: events.Principal{
				Type: directoryspec.PrincipalHubUser, DID: follower,
			},
			AggregateType: federationspec.AggregateHubPost,
			AggregateID:   post.PostID, AggregateVersion: post.Version,
			Payload: payload,
		}
	}
	return events.EnqueueAll(ctx, q, outgoing)
}

// applyTimelinePostAdded adds the post to the destination's Timeline only
// while the destination follows the author or the follow is pending
// (PST-TL-005).
func applyTimelinePostAdded(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubTimelinePostAddedPayload
	if err := hubreplies.DecodeEvent(event, &payload); err != nil {
		return err
	}
	if err := hubreplies.CheckEvent(event, federationspec.AggregateHubPost,
		string(payload.PostID), payload.Validate()); err != nil {
		return err
	}
	author, err := dbvalue.ParseUUID(string(payload.AuthorHubUserDID))
	if err != nil {
		return err
	}
	reader := event.Destination.DID
	if author == reader {
		return fmt.Errorf("%s names the reader as author", event.Kind)
	}
	q := sqlc.New(tx)
	// The lock orders this insert against an unfollow or block that deletes
	// the author's entries.
	row, err := q.LockHubRelationshipCopy(ctx, sqlc.LockHubRelationshipCopyParams{
		LocalHubUserDid: reader, RemoteHubUserDid: author,
	})
	if isNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock relationship copy: %w", err)
	}
	// The authority fans out only to accepted followers, so a post that
	// arrives while the copy is pending was made after the accept and before
	// the settle. Settle deletes it again when the follow ends in none or
	// rejected.
	if row.FollowState != sqlc.VetchiumHubFollowStateFollowing &&
		row.FollowState != sqlc.VetchiumHubFollowStatePending {
		return nil
	}
	authorUser := User{
		DID: author, Handle: string(payload.AuthorHandle),
		TenantID: string(payload.AuthorTenantID),
	}
	if payload.RepeatOf == nil {
		return AddTimelinePost(ctx, q, reader, authorUser,
			string(payload.PostID), payload.PostCreatedAt)
	}
	owner, err := dbvalue.ParseUUID(string(payload.RepeatOf.OwnerHubUserDID))
	if err != nil {
		return err
	}
	// The reader sees their own post through their own Timeline, and a muted
	// or blocked owner stays out of it (PST-RPT-010).
	if owner == reader {
		return nil
	}
	hidden, err := q.ListHubMutedOrBlockedAmong(ctx, sqlc.ListHubMutedOrBlockedAmongParams{
		ReaderHubUserDid: reader, Dids: []pgtype.UUID{owner},
	})
	if err != nil {
		return fmt.Errorf("read muted or blocked owner: %w", err)
	}
	if len(hidden) > 0 {
		return nil
	}
	return AddTimelineRepeat(ctx, q, reader, authorUser, User{
		DID: owner, Handle: string(payload.RepeatOf.OwnerHandle),
		TenantID: string(payload.RepeatOf.OwnerTenantID),
	}, string(payload.RepeatOf.PostID), payload.PostCreatedAt)
}

// applyFollowEnded clears the follower when the event is newer than the last
// follow applied (PST-FOL-009).
func applyFollowEnded(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubFollowEndedPayload
	if err := hubreplies.DecodeEvent(event, &payload); err != nil {
		return err
	}
	if err := hubreplies.CheckEvent(event, federationspec.AggregateHubFollow,
		string(payload.FollowerHubUserDID), payload.Validate()); err != nil {
		return err
	}
	follower, err := dbvalue.ParseUUID(string(payload.FollowerHubUserDID))
	if err != nil {
		return err
	}
	followee, err := dbvalue.ParseUUID(string(payload.FolloweeHubUserDID))
	if err != nil {
		return err
	}
	if followee != event.Destination.DID || follower == followee {
		return fmt.Errorf("%s names another followed user", event.Kind)
	}
	q := sqlc.New(tx)
	if _, err := q.LockHubRelationship(ctx, sqlc.LockHubRelationshipParams{
		LocalHubUserDid: followee, RemoteHubUserDid: follower,
	}); isNoRows(err) {
		// The unfollow overtook its follow command. The row records the
		// sequence, so the late command is a no-op. The row holds no handle
		// and no tenant, so the idle scrub (PST-REL-015) matches it. The
		// command fills in both.
		if err := q.EnsureHubRelationship(ctx, sqlc.EnsureHubRelationshipParams{
			LocalHubUserDid: followee, RemoteHubUserDid: follower,
			RemoteHandle: "", RemoteTenantID: "",
		}); err != nil {
			return fmt.Errorf("ensure relationship: %w", err)
		}
		if _, err := q.LockHubRelationship(ctx, sqlc.LockHubRelationshipParams{
			LocalHubUserDid: followee, RemoteHubUserDid: follower,
		}); err != nil {
			return fmt.Errorf("lock relationship: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("lock relationship: %w", err)
	}
	cleared, err := q.ClearHubFollower(ctx, sqlc.ClearHubFollowerParams{
		LocalHubUserDid: followee, RemoteHubUserDid: follower,
		FollowerSeq: payload.FollowSeq,
	})
	if err != nil {
		return fmt.Errorf("clear follower: %w", err)
	}
	if cleared.WasFollower {
		if err := q.InsertHubFollowerDelta(ctx, sqlc.InsertHubFollowerDeltaParams{
			HubUserDid: followee, Delta: -1,
		}); err != nil {
			return fmt.Errorf("record follower count: %w", err)
		}
	}
	return nil
}

// relationshipTransition decides the copy's new follow state and follow_seq
// for one hub-relationship-changed event (PST-REL-006). endsFollow is true
// when an active copy became rejected. The payload's follower_seq is the
// authority's sequence at block time. A copy with follow_seq at or below it
// was accepted before the block, so the receiver raises follow_seq and ends
// the follow there. An active copy above it was made after the unblock that
// undid this block, or the authority has not judged it yet; the authority
// judges it correctly, so the copy stays. A redundant end is a no-op at the
// authority.
//
// A newer event can overtake an older one, and the older one is then dropped
// as superseded. So every unblock carries the authority's follower_seq, and a
// following or pending copy whose follow_seq the authority already passed
// converges on "not a follower" (an unblock row was blocked, so it never
// follows).
func relationshipTransition(
	state sqlc.VetchiumHubFollowState, seq int64,
	payload federationspec.HubRelationshipChangedPayload,
) (newState sqlc.VetchiumHubFollowState, newSeq int64, endsFollow bool) {
	active := state == sqlc.VetchiumHubFollowStatePending ||
		state == sqlc.VetchiumHubFollowStateFollowing
	switch {
	case payload.Blocked && active && seq <= payload.FollowerSeq:
		return sqlc.VetchiumHubFollowStateRejected, seq + 1, true
	case payload.Blocked:
		return state, seq, false
	case state == sqlc.VetchiumHubFollowStateRejected:
		return sqlc.VetchiumHubFollowStateNone, seq, false
	case active && seq <= payload.FollowerSeq:
		return sqlc.VetchiumHubFollowStateNone, seq, false
	}
	return state, seq, false
}

// applyRelationshipChanged updates the destination's copy of the owner's
// block and follow state and deletes the owner's Timeline entries when the
// follow ends (PST-REL-006).
func applyRelationshipChanged(
	ctx context.Context, tx pgx.Tx, event events.Event,
) error {
	var payload federationspec.HubRelationshipChangedPayload
	if err := hubreplies.DecodeEvent(event, &payload); err != nil {
		return err
	}
	if err := hubreplies.CheckEvent(event, federationspec.AggregateHubRelationship,
		string(payload.OwnerHubUserDID), payload.Validate()); err != nil {
		return err
	}
	owner, err := dbvalue.ParseUUID(string(payload.OwnerHubUserDID))
	if err != nil {
		return err
	}
	remote, err := dbvalue.ParseUUID(string(payload.RemoteHubUserDID))
	if err != nil {
		return err
	}
	if remote != event.Destination.DID || owner == remote {
		return fmt.Errorf("%s names another user", event.Kind)
	}
	q := sqlc.New(tx)
	// The lock orders this change against a follow, unfollow, or settle.
	state, seq := sqlc.VetchiumHubFollowStateNone, int64(0)
	row, err := q.LockHubRelationshipCopy(ctx, sqlc.LockHubRelationshipCopyParams{
		LocalHubUserDid: remote, RemoteHubUserDid: owner,
	})
	if err == nil {
		state, seq = row.FollowState, row.FollowSeq
	} else if !isNoRows(err) {
		return fmt.Errorf("lock relationship copy: %w", err)
	}
	newState, newSeq, endsFollow := relationshipTransition(state, seq, payload)
	if err := q.ApplyHubRelationshipChanged(ctx, sqlc.ApplyHubRelationshipChangedParams{
		LocalHubUserDid: remote, RemoteHubUserDid: owner,
		RemoteHandle:   string(payload.OwnerHandle),
		RemoteTenantID: string(payload.OwnerTenantID),
		Blocked:        payload.Blocked, FollowState: newState, FollowSeq: newSeq,
	}); err != nil {
		return fmt.Errorf("apply relationship change: %w", err)
	}
	converged := newState == sqlc.VetchiumHubFollowStateNone &&
		(state == sqlc.VetchiumHubFollowStatePending ||
			state == sqlc.VetchiumHubFollowStateFollowing)
	if payload.Blocked || converged {
		if err := deleteTimelineEntries(ctx, q, remote, owner); err != nil {
			return err
		}
	}
	if !endsFollow {
		return nil
	}
	// The command may still be on its way to the owner's tenant, or the owner
	// may have accepted a follow made after the unblock that follows this
	// block. The higher follow_seq makes the command a no-op there, or clears
	// the follower it made.
	if err := announceUnfollow(ctx, q, remote, owner, newSeq); err != nil {
		return err
	}
	return writeAudit(ctx, q, auditEvent{
		tenantID: event.TenantID, action: "hub.follow.ended",
		entityID: dbvalue.FormatUUID(owner), source: "federation-event",
		actorType: "federation-event", actorID: dbvalue.FormatUUID(event.EventID),
		actorDID: remote, subjectDID: remote,
		payload: map[string]any{"follow_seq": newSeq, "reason": "blocked"},
	})
}
