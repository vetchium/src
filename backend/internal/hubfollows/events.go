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
		events.PayloadOrigin(directoryspec.PrincipalHubUser,
			func(p *federationspec.HubFollowEndedPayload) string {
				return string(p.FollowerHubUserDID)
			}))
	registry.Register(federationspec.HubRelationshipChangedKind,
		applyRelationshipChanged,
		events.PayloadOrigin(directoryspec.PrincipalHubUser,
			func(p *federationspec.HubRelationshipChangedPayload) string {
				return string(p.OwnerHubUserDID)
			}))
	registry.RegisterShardDestination(federationspec.HubTimelinePostAddedKind,
		applyTimelinePostAdded,
		events.PayloadOrigin(directoryspec.PrincipalHubUser,
			func(p *federationspec.HubTimelinePostAddedPayload) string {
				return string(p.AuthorHubUserDID)
			}))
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

// TimelinePostEvents returns hub-timeline-post-added for post, one for each
// number in numbers (PST-TL-004). The caller enqueues them in its transaction;
// the receiver of each finds the readers of its number.
func TimelinePostEvents(post TimelinePost, numbers []int32) []events.Outgoing {
	payload := federationspec.HubTimelinePostAddedPayload{
		AuthorHubUserDID: hub.HubUserDID(dbvalue.FormatUUID(post.Author.DID)),
		AuthorHandle:     hub.HubHandle(post.Author.Handle),
		AuthorCountryShardID: directoryspec.CountryShardID(
			post.Author.CountryShardID),
		PostID:        hubposts.PostID(post.PostID),
		PostCreatedAt: post.CreatedAt,
	}
	if post.RepeatOf != nil {
		payload.RepeatOf = &federationspec.HubTimelineRepeatOf{
			OwnerHubUserDID: hub.HubUserDID(dbvalue.FormatUUID(post.RepeatOf.Owner.DID)),
			OwnerHandle:     hub.HubHandle(post.RepeatOf.Owner.Handle),
			OwnerCountryShardID: directoryspec.CountryShardID(
				post.RepeatOf.Owner.CountryShardID),
			PostID: hubposts.PostID(post.RepeatOf.PostID),
		}
	}
	outgoing := make([]events.Outgoing, len(numbers))
	for index, number := range numbers {
		outgoing[index] = events.Outgoing{
			Kind:                      federationspec.HubTimelinePostAddedKind,
			DestinationCountryShardID: number,
			AggregateType:             federationspec.AggregateHubPost,
			AggregateID:               post.PostID, AggregateVersion: post.Version,
			Payload: payload,
		}
	}
	return outgoing
}

// AddTimelineEntries adds post to the Timeline of every reader of number whose
// copy of the author is following or pending, in one statement (PST-TL-005).
// q runs in a transaction that names number.
func AddTimelineEntries(
	ctx context.Context, q *sqlc.Queries, number int32, post TimelinePost,
) error {
	if post.RepeatOf == nil {
		if _, err := q.InsertHubTimelineEntriesForReaders(ctx,
			sqlc.InsertHubTimelineEntriesForReadersParams{
				CountryShardID:       number,
				AuthorHubUserDid:     post.Author.DID,
				AuthorHandle:         post.Author.Handle,
				AuthorCountryShardID: post.Author.CountryShardID,
				PostID:               post.PostID,
				EntryAt:              dbvalue.Timestamp(post.CreatedAt),
			}); err != nil {
			return fmt.Errorf("insert timeline entries: %w", err)
		}
		return nil
	}
	if _, err := q.InsertHubTimelineRepeatEntriesForReaders(ctx,
		sqlc.InsertHubTimelineRepeatEntriesForReadersParams{
			CountryShardID:       number,
			RepeaterHubUserDid:   post.Author.DID,
			AuthorHubUserDid:     post.RepeatOf.Owner.DID,
			AuthorHandle:         post.RepeatOf.Owner.Handle,
			AuthorCountryShardID: post.RepeatOf.Owner.CountryShardID,
			PostID:               post.RepeatOf.PostID,
			EntryAt:              dbvalue.Timestamp(post.CreatedAt),
			RepeaterHandle:       dbvalue.Text(post.Author.Handle),
			RepeaterCountryShardID: pgtype.Int4{
				Int32: post.Author.CountryShardID, Valid: true,
			},
		}); err != nil {
		return fmt.Errorf("insert timeline repeat entries: %w", err)
	}
	return nil
}

// applyTimelinePostAdded adds the post to the Timelines of the number that the
// event names.
func applyTimelinePostAdded(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubTimelinePostAddedPayload
	if err := hubreplies.DecodeEvent(event, &payload); err != nil {
		return err
	}
	if event.DestinationCountryShardID == 0 ||
		event.AggregateType != federationspec.AggregateHubPost {
		return fmt.Errorf("%s for %d %s", event.Kind,
			event.DestinationCountryShardID, event.AggregateType)
	}
	if fields := payload.Validate(); len(fields) > 0 {
		return fmt.Errorf("invalid %s payload: %v", event.Kind, fields)
	}
	if event.AggregateID != string(payload.PostID) {
		return fmt.Errorf("%s aggregate %q does not match its payload",
			event.Kind, event.AggregateID)
	}
	author, err := dbvalue.ParseUUID(string(payload.AuthorHubUserDID))
	if err != nil {
		return err
	}
	post := TimelinePost{
		PostID: string(payload.PostID), CreatedAt: payload.PostCreatedAt,
		Author: User{
			DID: author, Handle: string(payload.AuthorHandle),
			// The sender's checked number, not the payload's claim.
			CountryShardID: event.SourceCountryShardID,
		},
	}
	if payload.RepeatOf != nil {
		owner, err := dbvalue.ParseUUID(string(payload.RepeatOf.OwnerHubUserDID))
		if err != nil {
			return err
		}
		post.RepeatOf = &RepeatOf{
			Owner: User{
				DID: owner, Handle: string(payload.RepeatOf.OwnerHandle),
				// A third account: a routing hint in these rows only.
				CountryShardID: int32(payload.RepeatOf.OwnerCountryShardID),
			},
			PostID: string(payload.RepeatOf.PostID),
		}
	}
	return AddTimelineEntries(
		ctx, sqlc.New(tx), event.DestinationCountryShardID, post,
	)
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
		// and no number, so the idle scrub (PST-REL-015) matches it. The
		// command fills in both.
		if err := q.EnsureHubRelationship(ctx, sqlc.EnsureHubRelationshipParams{
			LocalHubUserDid: followee, RemoteHubUserDid: follower,
			RemoteHandle: "", RemoteCountryShardID: 0,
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
		RemoteHandle:         string(payload.OwnerHandle),
		RemoteCountryShardID: event.SourceCountryShardID,
		Blocked:              payload.Blocked, FollowState: newState, FollowSeq: newSeq,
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
