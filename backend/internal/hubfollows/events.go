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
	return AddTimelinePost(ctx, q, reader, User{
		DID: author, Handle: string(payload.AuthorHandle),
		TenantID: string(payload.AuthorTenantID),
	}, string(payload.PostID), payload.PostCreatedAt)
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
		// sequence, so the late command is a no-op; the command fills in the
		// follower's handle.
		if err := q.EnsureHubRelationship(ctx, sqlc.EnsureHubRelationshipParams{
			LocalHubUserDid: followee, RemoteHubUserDid: follower,
			RemoteHandle: "", RemoteTenantID: event.SourceTenantID,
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
		if err := q.AddHubFollowerCount(ctx, sqlc.AddHubFollowerCountParams{
			HubUserDid: followee, Delta: -1,
		}); err != nil {
			return fmt.Errorf("count follower: %w", err)
		}
	}
	return nil
}

// applyRelationshipChanged updates the destination's copy of the owner's
// block and, on a block, deletes the owner's Timeline entries (PST-REL-006).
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
	if _, err := q.ApplyHubRelationshipChanged(ctx, sqlc.ApplyHubRelationshipChangedParams{
		LocalHubUserDid: remote, RemoteHubUserDid: owner,
		RemoteHandle: string(payload.OwnerHandle), RemoteTenantID: string(payload.OwnerTenantID),
		Blocked: payload.Blocked,
	}); err != nil {
		return fmt.Errorf("apply relationship change: %w", err)
	}
	if payload.Blocked {
		if err := deleteTimelineEntries(ctx, q, remote, owner); err != nil {
			return err
		}
	}
	return nil
}
