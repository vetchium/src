package hubreplies

import (
	"testing"

	"backend/internal/dbvalue"

	"backend/internal/shardtest"
)

// Every row of the register command and of the reply-edited event has the post
// owner's number.
func TestReplyWritesThePostOwnersNumberIntegration(t *testing.T) {
	f := newFixture(t)
	owner, replier := f.newUser(), f.newUser()
	post, reply := f.newPost(owner, ""), f.newID()
	commandID := mustUUID(t)
	f.registerAs(owner, dbvalue.FormatUUID(commandID),
		f.payload(post, reply, "", replier))
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"hub_post_replies"},
		`SELECT xmin::text FROM vetchium.hub_post_replies
        WHERE reply_id = $1`, reply)
	// The reply's insert has a savepoint of its own, apart from the count.
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"hub_post_count_deltas"},
		`SELECT xmin::text FROM vetchium.hub_post_count_deltas
        WHERE post_id = $1`, post)
	f.edited(owner, replier, post, reply, 2, "edited", 2)
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"hub_post_replies", "federation_inbox"},
		`SELECT xmin::text FROM vetchium.federation_inbox
        WHERE aggregate_id = $1`, reply)
}
