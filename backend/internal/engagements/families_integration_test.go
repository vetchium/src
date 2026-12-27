package engagements

import (
	"testing"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/orgs/marketplace"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/federation/commands/commandtest"
)

func TestEndEngagementBetweenTwoNumbersIntegration(t *testing.T) {
	owner, app := commandtest.Pools(t)
	consumers := commandtest.OwnerIn(t, commandtest.Authority)
	providers := commandtest.OwnerIn(t, commandtest.Initiator)
	registry := commands.NewRegistry()
	Register(registry)
	seed := func(t *testing.T, version marketplace.EngagementVersion) commandtest.Case {
		consumer, _ := seedOrg(t, consumers)
		provider, _ := seedOrg(t, providers)
		engagement := seedEngagement(t, consumers, consumer, provider)
		text := dbvalue.FormatUUID(engagement)
		key, digest := commandtest.Key(t)
		return commandtest.Case{
			Request: commands.Request{
				Kind: federationspec.EngagementEndKind,
				Authority: commands.Principal{
					Type: directoryspec.PrincipalOrg, DID: consumer,
				},
				AggregateID: text,
				Owner: commands.Owner{
					Type:           commands.OwnerOrgUser,
					ID:             dbvalue.FormatUUID(commandtest.NewID(t)),
					CountryShardID: commandtest.Initiator,
				},
				IdempotencyKey: key, RequestDigest: digest,
				Payload: federationspec.EngagementEndPayload{
					EngagementActorPayload: federationspec.EngagementActorPayload{
						EngagementID: marketplace.EngagementID(text),
						Version:      version,
						ProviderOrgDID: orgs.OrgDID(
							dbvalue.FormatUUID(provider)),
						ProviderDisplayName: "Talent Scouts",
						ActorDisplayName:    "Sam",
					},
				},
			},
			HandlerRow: `SELECT xmin::text FROM vetchium.org_engagements
                WHERE engagement_id = $1`,
			HandlerArgs: []any{engagement},
			HandlerTables: []string{
				"org_engagements", "audit_events", "federation_outbox",
			},
		}
	}
	commandtest.Run(t, commandtest.Family{
		Owner: owner, App: app, Registry: registry,
		Success: func(t *testing.T) commandtest.Case { return seed(t, 1) },
		Refusal: func(t *testing.T) commandtest.Case { return seed(t, 9) },
	})
}
