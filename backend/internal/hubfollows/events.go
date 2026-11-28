package hubfollows

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	federationspec "github.com/vetchium/src/typespec/federation"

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
		if err := DeleteTimelineEntries(ctx, q, remote, owner); err != nil {
			return fmt.Errorf("delete timeline entries: %w", err)
		}
	}
	return nil
}
