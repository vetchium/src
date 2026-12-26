package hubapply

import (
	"testing"

	"backend/internal/shardtest"
)

// Every row of a hubapply command has the Org's number.
func TestApplyWritesTheOrgsNumberIntegration(t *testing.T) {
	f := newFixture(t)
	commandID := newDID(t)
	if response := f.apply(t, commandID, newDID(t), 1, nil); response.Status >= 300 {
		t.Fatalf("response = %d %s", response.Status, response.Body)
	}
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"org_applications", "org_applicants", "org_application_history", "org_openings", "audit_events", "federation_outbox"},
		`SELECT xmin::text FROM vetchium.audit_events
        WHERE subject_org_did = $1 AND action = 'org.application.applied'`,
		f.orgDID)
}
