package workers

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/dbvalue"
	"backend/internal/postid"
)

func TestReapHubPendingFollowsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	reader := f.newUser()
	expired, waiting, following := f.newUser(), f.newUser(), f.newUser()
	for _, row := range []struct {
		author pgtype.UUID
		state  string
		age    string
	}{
		{expired, "pending", "31 days"},
		{waiting, "pending", "1 day"},
		{following, "following", "31 days"},
	} {
		f.exec(`INSERT INTO vetchium.hub_relationship_copies
            (local_hub_user_did, remote_hub_user_did, remote_handle,
             remote_country_shard_id, follow_state, follow_seq, followed_at)
            VALUES ($1, $2, 'author', 103, $3::text::vetchium.hub_follow_state,
                1, now() - $4::interval)`,
			reader, row.author, row.state, row.age)
	}
	postID, err := postid.New()
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO vetchium.hub_timeline_entries
        (reader_hub_user_did, author_hub_user_did, author_handle,
         author_country_shard_id, post_id, entry_at)
        VALUES ($1, $2, 'author', 103, $3, $4)`,
		reader, expired, postID, time.Now().UTC())

	copyOf := func(remote pgtype.UUID) string {
		return f.scalar(`SELECT follow_state::text || ':' || follow_seq
            FROM vetchium.hub_relationship_copies
            WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
			reader, remote)
	}
	for range 2 {
		if err := f.worker().reapHubPendingFollows(f.ctx); err != nil {
			t.Fatal(err)
		}
		if got := copyOf(expired); got != "none:2" {
			t.Fatalf("expired copy = %s", got)
		}
		if got := copyOf(waiting); got != "pending:1" {
			t.Fatalf("waiting copy = %s", got)
		}
		if got := copyOf(following); got != "following:1" {
			t.Fatalf("following copy = %s", got)
		}
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_timeline_entries
        WHERE reader_hub_user_did = $1`, reader); got != "0" {
		t.Fatalf("timeline entries = %s", got)
	}
	if got := f.scalar(`SELECT count(*)::text || ':' || max(aggregate_version)::text
        FROM vetchium.federation_outbox
        WHERE kind = 'hub-follow-ended' AND destination_principal_did = $1`,
		expired); got != "1:2" {
		t.Fatalf("hub-follow-ended events = %s", got)
	}
	// Two passes write one audit event: the second changed nothing.
	if got := f.scalar(`SELECT count(*)::text || ':' || min(actor_type)
        FROM vetchium.audit_events
        WHERE action = 'hub.follow.expired' AND entity_id = $1`,
		dbvalue.FormatUUID(expired)); got != "1:worker" {
		t.Fatalf("hub.follow.expired events = %s", got)
	}
}
