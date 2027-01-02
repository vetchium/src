package moderation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/events"
)

// hubUserEffect suspends or reinstates a Hub user and tells every number
// (MOD-USR-001, MOD-USR-004, MOD-USR-007). The lock on the user is the one
// that sign-in, the second factor, and a password reset take, so whatever they
// committed is there for the next statement to delete.
func hubUserEffect(
	ctx context.Context, q *sqlc.Queries,
	target sqlc.LockModerationCaseByIDRow, d Decision,
) error {
	user, err := q.LockModerationHubUser(ctx, target.OwnerDid)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrStateConflict
	}
	if err != nil {
		return fmt.Errorf("lock Hub user: %w", err)
	}
	suspend := d.Action == moderationspec.ActionSuspend
	from := sqlc.VetchiumHubUserStateDisabled
	if suspend {
		from = sqlc.VetchiumHubUserStateActive
	}
	if user.HubUserState != from {
		return ErrStateConflict
	}
	var version int64
	if suspend {
		version, err = q.SuspendModerationHubUser(ctx, target.OwnerDid)
	} else {
		version, err = q.ReinstateModerationHubUser(ctx, target.OwnerDid)
	}
	if err != nil {
		return fmt.Errorf("set Hub user state: %w", err)
	}
	shards, err := q.ListStoredCountryShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards: %w", err)
	}
	did := dbvalue.FormatUUID(target.OwnerDid)
	payload := federationspec.HubAccountModeratedPayload{
		HubUserDID:     hub.HubUserDID(did),
		Handle:         hub.HubHandle(user.Handle),
		CountryShardID: directoryspec.CountryShardID(user.CountryShardID),
		Suspended:      suspend,
	}
	outgoing := make([]events.Outgoing, len(shards))
	for index, shard := range shards {
		outgoing[index] = events.Outgoing{
			Kind:                      federationspec.HubAccountModeratedKind,
			DestinationCountryShardID: shard.CountryShardID,
			AggregateType:             federationspec.AggregateHubAccountModeration,
			AggregateID:               did, AggregateVersion: version,
			Payload: payload,
		}
	}
	return events.EnqueueAll(ctx, q, outgoing)
}
