package agencyconversations

import (
	"testing"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/orgs/openings"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/federation/commands/commandtest"
)

func TestChatRequestBetweenTwoNumbersIntegration(t *testing.T) {
	owner, app := commandtest.Pools(t)
	registry := commands.NewRegistry()
	Register(registry)
	seed := func(t *testing.T, engaged bool) commandtest.Case {
		f := newFixtureIn(t, commandtest.Authority)
		if engaged {
			f.sourcing(t)
		}
		did, handle := commandtest.SeedHubUser(t, owner, commandtest.Initiator)
		key, digest := commandtest.Key(t)
		return commandtest.Case{
			Request: commands.Request{
				Kind: federationspec.HubChatRequestKind,
				Authority: commands.Principal{
					Type: directoryspec.PrincipalOrg, DID: f.orgDID,
				},
				AggregateID: f.aggregate(did),
				Owner: commands.Owner{
					Type: commands.OwnerHubUser, ID: dbvalue.FormatUUID(did),
					CountryShardID: commandtest.Initiator,
				},
				IdempotencyKey: key, RequestDigest: digest,
				Payload: federationspec.HubChatRequestPayload{
					AgencyOrgDID: f.agencyDID(), HubUserDID: hubUser(did),
					HubUserDisplayName: "Ada King",
					HubUserHandle:      hub.HubHandle(handle),
					ConsumerDomain:     "client.example",
					OpeningNumber:      openings.OpeningNumber(7),
					WindowSeconds:      ninetyDays,
				},
			},
			HandlerRow: `SELECT xmin::text FROM vetchium.org_chat_requests
                WHERE org_did = $1`,
			HandlerArgs: []any{f.orgDID},
			HandlerTables: []string{
				"org_contacts", "org_chat_requests", "audit_events",
			},
		}
	}
	commandtest.Run(t, commandtest.Family{
		Owner: owner, App: app, Registry: registry,
		Success: func(t *testing.T) commandtest.Case { return seed(t, true) },
		Refusal: func(t *testing.T) commandtest.Case { return seed(t, false) },
	})
}
