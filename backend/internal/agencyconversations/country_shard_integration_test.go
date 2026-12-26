package agencyconversations

import (
	"testing"

	"backend/internal/shardtest"
)

// Every row of a chat request command has the agency's number.
func TestChatRequestWritesTheAgencysNumberIntegration(t *testing.T) {
	f := newFixture(t)
	f.sourcing(t)
	hubDID := newID(t)
	if response, _ := f.hubRequest(t, hubDID, 7, "Is it open?"); response.Status != 200 {
		t.Fatalf("response = %d %s", response.Status, response.Body)
	}
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"org_contacts", "org_chat_requests", "audit_events"},
		`SELECT xmin::text FROM vetchium.org_chat_requests WHERE org_did = $1`,
		f.orgDID)
}
