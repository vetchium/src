package workers

import (
	"testing"
)

func (f *postsFixture) clearFanOutAudit() {
	f.exec(`DELETE FROM vetchium.audit_events WHERE action = 'hub.post.fanned-out'`)
}

// 2,500 followers need three commits of 1,000, 1,000, and 500 events; the
// last commit finds the page short and marks the post done (PST-TL-003).
func TestFanOutHubPostsPagesFollowersAndMarksDoneIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	author := f.newUser()
	post := f.newPost(author, false)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = $1`, post)
	})
	f.exec(`INSERT INTO vetchium.hub_relationships
        (local_hub_user_did, remote_hub_user_did, remote_handle, remote_tenant_id,
         is_follower, followed_at)
        SELECT $1, overlay(gen_random_uuid()::text placing '7' from 15 for 1)::uuid, 'follower', 'sgp', true, now()
        FROM generate_series(1, 2500)`, author)
	// A relationship that does not follow gets no event.
	f.exec(`INSERT INTO vetchium.hub_relationships
        (local_hub_user_did, remote_hub_user_did, remote_handle, remote_tenant_id)
        VALUES ($1, overlay(gen_random_uuid()::text placing '7' from 15 for 1)::uuid, 'stranger', 'sgp')`, author)

	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.federation_outbox
        WHERE kind = 'hub-timeline-post-added' AND aggregate_id = $1
          AND aggregate_type = 'hub_post'`, post); got != "2500" {
		t.Fatalf("events = %s, want 2500", got)
	}
	if got := f.scalar(`SELECT count(DISTINCT destination_principal_did)::text
        FROM vetchium.federation_outbox
        WHERE kind = 'hub-timeline-post-added' AND aggregate_id = $1`, post); got != "2500" {
		t.Fatalf("distinct followers = %s", got)
	}
	if got := f.scalar(`SELECT (fanout_done_at IS NOT NULL)::text
        FROM vetchium.hub_posts WHERE post_id = $1`, post); got != "true" {
		t.Fatalf("fanout done = %s", got)
	}
	if got := f.auditCounts("hub.post.fanned-out", post); got != "[1000 1000 500]" {
		t.Fatalf("audit counts = %s", got)
	}

	// A second run finds nothing pending and enqueues nothing.
	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.federation_outbox
        WHERE aggregate_id = $1`, post); got != "2500" {
		t.Fatalf("events after a second run = %s", got)
	}
}

// A post removed before its fan-out sends nothing and is marked done.
func TestFanOutHubPostsMarksARemovedPostDoneWithoutEventsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	author := f.newUser()
	post := f.newPost(author, true)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = $1`, post)
	})
	f.exec(`INSERT INTO vetchium.hub_relationships
        (local_hub_user_did, remote_hub_user_did, remote_handle, remote_tenant_id,
         is_follower, followed_at)
        SELECT $1, overlay(gen_random_uuid()::text placing '7' from 15 for 1)::uuid, 'follower', 'sgp', true, now()
        FROM generate_series(1, 3)`, author)

	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.federation_outbox
        WHERE aggregate_id = $1`, post); got != "0" {
		t.Fatalf("events = %s, want 0", got)
	}
	if got := f.scalar(`SELECT (fanout_done_at IS NOT NULL)::text
        FROM vetchium.hub_posts WHERE post_id = $1`, post); got != "true" {
		t.Fatalf("fanout done = %s", got)
	}
	if got := f.auditCounts("hub.post.fanned-out", post); got != "[0]" {
		t.Fatalf("audit counts = %s", got)
	}
}
