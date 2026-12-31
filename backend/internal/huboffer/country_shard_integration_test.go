package huboffer

import (
	"testing"

	"backend/internal/dbvalue"

	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/shardtest"
)

// Every row of a huboffer command has the Org's number.
func TestAnswerWritesTheOrgsNumberIntegration(t *testing.T) {
	f := newFixture(t)
	applicant := newDID(t)
	f.seed(t, applicant, 1, "offered")
	commandID := newDID(t)
	if response := f.answer(t, federationspec.HubAcceptOfferKind, commandID, applicant, 1, 1); response.Status >= 300 {
		t.Fatalf("response = %d %s", response.Status, response.Body)
	}
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"org_applications", "org_application_offers", "audit_events", "federation_outbox"},
		`SELECT xmin::text FROM vetchium.audit_events WHERE actor_id = $1`,
		dbvalue.FormatUUID(applicant))
}
