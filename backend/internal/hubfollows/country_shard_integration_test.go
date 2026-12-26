package hubfollows

import (
	"testing"

	"backend/internal/dbvalue"

	"backend/internal/shardtest"
)

// Every row of the follow command and of the follow-ended event has the
// followed user's number.
func TestFollowWritesTheFolloweesNumberIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.execute(follower, followee, 1)
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"hub_relationships", "hub_user_count_deltas", "audit_events"},
		`SELECT xmin::text FROM vetchium.audit_events
        WHERE action = 'hub.follow.accepted' AND entity_id = $1`, dbvalue.FormatUUID(follower.DID))
	f.ended(mustUUID(t), follower, followee, 2)
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"hub_relationships", "hub_user_count_deltas", "federation_inbox"},
		`SELECT xmin::text FROM vetchium.federation_inbox
        WHERE aggregate_id = $1`, dbvalue.FormatUUID(follower.DID))
}
