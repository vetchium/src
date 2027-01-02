package providerwork

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/shardtest"
)

// A provider's write on the work of a hidden Opening is refused (MOD-OPN-003).
func TestProviderWorkOnAHiddenOpeningIntegration(t *testing.T) {
	owner, app := pools(t)
	client, _ := seedOrg(t, owner)
	provider := newID(t)
	engagement := seedEngagement(t, owner, client, provider)
	_, work, interview := seedInterview(t, owner, client, provider, engagement)
	exec(t, owner, `UPDATE vetchium.org_openings SET moderation_hidden_at = now()
        WHERE org_did = $1`, client)

	registry := commands.NewRegistry()
	Register(registry)
	body, err := json.Marshal(cancelInterview(engagement, work, provider, 1))
	if err != nil {
		t.Fatal(err)
	}
	id := newID(t)
	response, err := commands.NewExecutor(commands.ExecutorConfig{
		Pool: app, TenantID: "sgp", Registry: registry, Directory: elsewhere{},
		Shards: shardtest.Holders{
			directoryspec.CountryShardID(shardtest.Number): "sgp", 101: "usa1",
		},
	}).Execute(context.Background(), commands.Command{
		CommandID: id, CorrelationID: id, SourceTenantID: "usa1",
		Kind:                    federationspec.WorkCancelInterviewKind,
		InitiatorCountryShardID: 101,
		AuthorityCountryShardID: shardtest.Number,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalOrg, DID: client,
		},
		AggregateID: dbvalue.FormatUUID(work), Payload: body,
	})
	if err != nil || response.Status != 409 ||
		!strings.Contains(string(response.Body), "org-opening-hidden") {
		t.Fatalf("response = %d %s, %v", response.Status, response.Body, err)
	}
	var status string
	if err := owner.QueryRow(context.Background(), `SELECT interview_state::text
        FROM vetchium.org_interviews WHERE org_interview_id = $1`,
		interview).Scan(&status); err != nil || status != "scheduled" {
		t.Fatalf("interview = %s, %v", status, err)
	}
}
