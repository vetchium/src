package agencycontacts

import (
	"testing"

	"backend/internal/dbvalue"

	"backend/internal/shardtest"
)

// Every row of an applied account deletion has the agency's number.
func TestAccountDeletionWritesTheAgencysNumberIntegration(t *testing.T) {
	f := newFixture(t)
	agency := f.agency(t)
	gone := newID(t)
	f.contact(t, agency, gone, true)
	f.accountDeleted(t, agency, gone)
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"org_conversations", "federation_inbox"},
		`SELECT xmin::text FROM vetchium.federation_inbox
        WHERE aggregate_id = $1`, dbvalue.FormatUUID(gone))
}
