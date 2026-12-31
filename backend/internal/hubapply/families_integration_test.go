package hubapply

import (
	"testing"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/orgs/openings"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/federation/commands/commandtest"
)

func TestApplyBetweenTwoNumbersIntegration(t *testing.T) {
	owner, app := commandtest.Pools(t)
	registry := commands.NewRegistry()
	Register(registry)
	seed := func(t *testing.T, opening int32) commandtest.Case {
		org := newFixtureIn(t, commandtest.Authority).orgDID
		applicant, _ := commandtest.SeedHubUser(t, owner, commandtest.Initiator)
		key, digest := commandtest.Key(t)
		return commandtest.Case{
			Request: commands.Request{
				Kind: federationspec.HubApplyKind,
				Authority: commands.Principal{
					Type: directoryspec.PrincipalOrg, DID: org,
				},
				AggregateID: dbvalue.FormatUUID(org) + ":1",
				Owner: commands.Owner{
					Type: commands.OwnerHubUser, ID: dbvalue.FormatUUID(applicant),
					CountryShardID: commandtest.Initiator,
				},
				IdempotencyKey: key, RequestDigest: digest,
				Payload: federationspec.HubApplyPayload{
					OpeningNumber: openings.OpeningNumber(opening),
					ApplicantDID:  ptrDID(applicant), Snapshot: snapshot(),
				},
			},
			HandlerRow: `SELECT a.xmin::text FROM vetchium.org_applications AS a
                JOIN vetchium.org_openings AS o USING (org_opening_id)
                WHERE o.org_did = $1`,
			HandlerArgs: []any{org},
			HandlerTables: []string{
				"org_applications", "org_applicants", "org_application_history",
				"org_openings", "audit_events", "federation_outbox",
			},
		}
	}
	commandtest.Run(t, commandtest.Family{
		Owner: owner, App: app, Registry: registry,
		Success: func(t *testing.T) commandtest.Case { return seed(t, 1) },
		Refusal: func(t *testing.T) commandtest.Case { return seed(t, 2) },
	})
}
