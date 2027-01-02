// Package hubaccounts keeps what a country_shard knows of Hub users whose home
// it need not be: which of them an administrator suspended
// (agent-guides/moderation.md, Suspended Hub users).
package hubaccounts

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/events"
)

// RegisterEvents adds the account event receivers to registry.
func RegisterEvents(registry *events.Registry) {
	registry.RegisterShardDestination(federationspec.HubAccountModeratedKind,
		applyModerated,
		events.PayloadOrigin(directoryspec.PrincipalHubUser,
			func(p *federationspec.HubAccountModeratedPayload) string {
				return string(p.HubUserDID)
			}))
}

// applyModerated records a suspension or a reinstatement for the number that
// the event names (MOD-USR-004).
func applyModerated(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubAccountModeratedPayload
	if err := events.DecodePayload(event, &payload); err != nil {
		return err
	}
	if event.DestinationCountryShardID == 0 ||
		event.AggregateType != federationspec.AggregateHubAccountModeration {
		return fmt.Errorf("%s for %d %s", event.Kind,
			event.DestinationCountryShardID, event.AggregateType)
	}
	if fields := payload.Validate(); len(fields) > 0 {
		return fmt.Errorf("invalid %s payload: %v", event.Kind, fields)
	}
	if event.AggregateID != string(payload.HubUserDID) {
		return fmt.Errorf("%s aggregate %q does not match its payload",
			event.Kind, event.AggregateID)
	}
	did, err := dbvalue.ParseUUID(string(payload.HubUserDID))
	if err != nil {
		return err
	}
	return sqlc.New(tx).SetHubSuspendedAccount(ctx,
		sqlc.SetHubSuspendedAccountParams{
			HubUserDid: did, Handle: string(payload.Handle),
			// The sender's checked number, not the payload's claim.
			AccountCountryShardID: event.SourceCountryShardID,
			Suspended:             payload.Suspended,
			Version:               event.AggregateVersion,
		})
}
