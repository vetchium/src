package providerwork

import (
	"testing"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/federation/commands/commandtest"
)

func TestCancelWorkInterviewBetweenTwoNumbersIntegration(t *testing.T) {
	owner, app := commandtest.Pools(t)
	clients := commandtest.OwnerIn(t, commandtest.Authority)
	providers := commandtest.OwnerIn(t, commandtest.Initiator)
	registry := commands.NewRegistry()
	Register(registry)
	seed := func(t *testing.T, number int32) commandtest.Case {
		client, _ := seedOrg(t, clients)
		provider, _ := seedOrg(t, providers)
		engagement := seedEngagement(t, clients, client, provider)
		_, work, interview := seedInterview(t, clients, client, provider, engagement)
		key, digest := commandtest.Key(t)
		return commandtest.Case{
			Request: commands.Request{
				Kind: federationspec.WorkCancelInterviewKind,
				Authority: commands.Principal{
					Type: directoryspec.PrincipalOrg, DID: client,
				},
				AggregateID: dbvalue.FormatUUID(work),
				Owner: commands.Owner{
					Type:           commands.OwnerOrgUser,
					ID:             dbvalue.FormatUUID(commandtest.NewID(t)),
					CountryShardID: commandtest.Initiator,
				},
				IdempotencyKey: key, RequestDigest: digest,
				Payload: cancelInterview(engagement, work, provider, number),
			},
			HandlerRow: `SELECT xmin::text FROM vetchium.org_interviews
                WHERE org_interview_id = $1`,
			HandlerArgs: []any{interview},
			HandlerTables: []string{
				"org_applications", "org_interviews", "org_application_history",
				"audit_events", "federation_outbox",
			},
		}
	}
	commandtest.Run(t, commandtest.Family{
		Owner: owner, App: app, Registry: registry,
		Success: func(t *testing.T) commandtest.Case { return seed(t, 1) },
		Refusal: func(t *testing.T) commandtest.Case { return seed(t, 9) },
	})
}
