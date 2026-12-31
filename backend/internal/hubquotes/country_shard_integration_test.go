package hubquotes

import (
	"testing"

	"backend/internal/shardtest"
)

// Every row of an applied event has the post owner's number.
func TestQuotedWritesTheOwnersNumberIntegration(t *testing.T) {
	f := newFixture(t)
	owner, other := f.newUser(), f.newUser()
	original, quote := f.newPost(owner, ""), f.newID()
	f.quoted(owner, other, original, quote, 1)
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"hub_post_quotes", "hub_post_count_deltas", "federation_inbox"},
		`SELECT xmin::text FROM vetchium.federation_inbox
        WHERE aggregate_id = $1`, quote)
}
