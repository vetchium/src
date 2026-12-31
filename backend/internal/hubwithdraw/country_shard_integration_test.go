package hubwithdraw

import (
	"testing"

	"backend/internal/dbvalue"

	"backend/internal/shardtest"
)

// Every row of a hubwithdraw command has the Org's number.
func TestWithdrawWritesTheOrgsNumberIntegration(t *testing.T) {
	f := newFixture(t)
	applicant := newDID(t)
	f.seed(t, applicant, 1, "submitted")
	commandID := newDID(t)
	if response := f.withdraw(t, commandID, applicant, 1); response.Status >= 300 {
		t.Fatalf("response = %d %s", response.Status, response.Body)
	}
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"org_applications", "audit_events", "federation_outbox"},
		`SELECT xmin::text FROM vetchium.audit_events WHERE actor_id = $1`,
		dbvalue.FormatUUID(applicant))
}
