package workers

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/postid"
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

func (f *postsFixture) addFollowers(author pgtype.UUID, count int) {
	f.t.Helper()
	f.exec(`INSERT INTO vetchium.hub_relationships
        (local_hub_user_did, remote_hub_user_did, remote_handle, remote_tenant_id,
         is_follower, followed_at)
        SELECT $1, overlay(gen_random_uuid()::text placing '7' from 15 for 1)::uuid, 'follower', 'sgp', true, now()
        FROM generate_series(1, $2::int)`, author, count)
}

func (f *postsFixture) fanOutEvents(post string) string {
	f.t.Helper()
	return f.scalar(`SELECT count(*)::text FROM vetchium.federation_outbox
        WHERE kind = 'hub-timeline-post-added' AND aggregate_id = $1`, post)
}

func (f *postsFixture) fanOutDone(post string) string {
	f.t.Helper()
	return f.scalar(`SELECT (fanout_done_at IS NOT NULL)::text
        FROM vetchium.hub_posts WHERE post_id = $1`, post)
}

// One commit finishes several small posts together, and a large account in
// front of them takes only the rest of the commit's 1,000 events.
func TestFanOutHubPostsOneCommitSharesEventsAmongPostsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	large := f.newUser()
	largePost := f.newPost(large, false)
	f.addFollowers(large, 3000)
	posts := []string{}
	for range 5 {
		author := f.newUser()
		post := f.newPost(author, false)
		f.addFollowers(author, 3)
		posts = append(posts, post)
	}
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = ANY($1)`,
			append(posts, largePost))
	})

	if found, err := f.worker().fanOutHubPostPage(f.ctx); err != nil || !found {
		t.Fatalf("commit = %v, %v", found, err)
	}
	for _, post := range posts {
		if got := f.fanOutEvents(post); got != "3" {
			t.Fatalf("small post events after one commit = %s, want 3", got)
		}
		if got := f.fanOutDone(post); got != "true" {
			t.Fatalf("small post done = %s", got)
		}
	}
	// The five small posts used 15 events; the large post got the rest of
	// its share and the surplus, within 1,000 events in all.
	if got := f.fanOutEvents(largePost); got != "985" {
		t.Fatalf("large post events after one commit = %s, want 985", got)
	}
	if got := f.fanOutDone(largePost); got != "false" {
		t.Fatalf("large post done = %s", got)
	}
}

// Each pending post gets an equal share of a commit, so posts of several large
// accounts all advance and none waits for another to finish.
func TestFanOutHubPostsLargePostsAdvanceTogetherIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	posts := []string{}
	for range 4 {
		author := f.newUser()
		post := f.newPost(author, false)
		f.addFollowers(author, 600)
		posts = append(posts, post)
	}
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = ANY($1)`, posts)
	})
	if _, err := f.worker().fanOutHubPostPage(f.ctx); err != nil {
		t.Fatal(err)
	}
	for _, post := range posts {
		if got := f.fanOutEvents(post); got != "250" {
			t.Fatalf("events after one commit = %s, want 250", got)
		}
	}
}

// A run keeps committing while work remains and its budget lasts, with no cap
// on commits, and always makes one commit. The budget bounds the run.
func TestFanOutHubPostsRunKeepsCommittingWithinItsBudgetIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	author := f.newUser()
	post := f.newPost(author, false)
	f.addFollowers(author, 3500)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = $1`, post)
	})
	worker := f.worker()
	worker.fanOutBudget = time.Nanosecond
	if err := worker.fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fanOutEvents(post); got != "1000" {
		t.Fatalf("events after an exhausted budget = %s, want one commit of 1000", got)
	}
	worker.fanOutBudget = time.Minute
	if err := worker.fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fanOutEvents(post); got != "3500" {
		t.Fatalf("events after a run with a budget = %s, want 3500", got)
	}
	if got := f.fanOutDone(post); got != "true" {
		t.Fatalf("done = %s", got)
	}
}

// One account's backlog of pending posts must not hold back the newer posts
// of other authors: each commit claims the newest pending posts too
// (PST-TL-003).
func TestFanOutHubPostsBacklogDoesNotStarveNewerPostsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	large := f.newUser()
	f.addFollowers(large, 3000)
	posts := []string{}
	for range hubFanOutOldestPosts + hubFanOutNewestPosts + 20 {
		posts = append(posts, f.newPost(large, false))
	}
	small := f.newUser()
	f.addFollowers(small, 3)
	newer := f.newPost(small, false)
	posts = append(posts, newer)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = ANY($1)`, posts)
	})

	if found, err := f.worker().fanOutHubPostPage(f.ctx); err != nil || !found {
		t.Fatalf("commit = %v, %v", found, err)
	}
	if got := f.fanOutEvents(newer); got != "3" {
		t.Fatalf("newer post events after one commit = %s, want 3", got)
	}
	if got := f.fanOutDone(newer); got != "true" {
		t.Fatalf("newer post done = %s", got)
	}
	// The oldest backlog posts advance too, so none waits for ever.
	if got := f.fanOutEvents(posts[0]); got == "0" {
		t.Fatal("the oldest post got no share of the commit")
	}
	// Posts in the middle of the backlog wait for a later commit.
	if got := f.fanOutEvents(posts[hubFanOutOldestPosts+5]); got != "0" {
		t.Fatalf("a middle post events = %s, want 0", got)
	}
}

// newRepeat stores a live Repeat by author of original, whose owner is owner
// with the handle "owner" in tenant "sgp".
func (f *postsFixture) newRepeat(author, owner pgtype.UUID, original string) string {
	f.t.Helper()
	id, err := postid.New()
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO vetchium.hub_posts (post_id, author_hub_user_did, kind,
            allow_replies, quote_target_type, quote_owner_principal_type,
            quote_owner_did, quote_owner_address, quote_owner_tenant_id,
            quote_target_id)
        VALUES ($1, $2, 'repeat', false, 'timeline_post', 'hub_user', $3,
            'owner', 'sgp', $4)`, id, author, owner, original)
	return id
}

// A Repeat fans out to the repeater's followers with repeat_of naming the
// original and its owner (PST-RPT-009).
func TestFanOutHubPostsSendsARepeatWithRepeatOfIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	repeater, owner := f.newUser(), f.newUser()
	original := f.newPost(owner, false)
	repeat := f.newRepeat(repeater, owner, original)
	f.addFollowers(repeater, 3)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = $1`, repeat)
	})

	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fanOutEvents(repeat); got != "3" {
		t.Fatalf("events = %s, want 3", got)
	}
	if got := f.scalar(`SELECT DISTINCT
            (convert_from(payload_bytes, 'UTF8')::jsonb -> 'repeat_of' ->> 'post_id')
            || ':' ||
            (convert_from(payload_bytes, 'UTF8')::jsonb -> 'repeat_of' ->> 'owner_hub_user_did')
            || ':' ||
            (convert_from(payload_bytes, 'UTF8')::jsonb -> 'repeat_of' ->> 'owner_handle')
            || ':' ||
            (convert_from(payload_bytes, 'UTF8')::jsonb ->> 'author_hub_user_did')
        FROM vetchium.federation_outbox WHERE aggregate_id = $1`, repeat); got !=
		original+":"+f.scalar(`SELECT $1::uuid::text`, owner)+":owner:"+
			f.scalar(`SELECT $1::uuid::text`, repeater) {
		t.Fatalf("payload = %s", got)
	}
	// A plain post carries no repeat_of.
	post := f.newPost(owner, false)
	f.addFollowers(owner, 1)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = $1`, post)
	})
	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT (convert_from(payload_bytes, 'UTF8')::jsonb ? 'repeat_of')::text
        FROM vetchium.federation_outbox WHERE aggregate_id = $1`, post); got != "false" {
		t.Fatalf("plain post has repeat_of = %s", got)
	}
}

// An undone Repeat stops its fan-out at the cursor (PST-RPT-009).
func TestFanOutHubPostsStopsAnUndoneRepeatMidCursorIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	repeater, owner := f.newUser(), f.newUser()
	original := f.newPost(owner, false)
	repeat := f.newRepeat(repeater, owner, original)
	f.addFollowers(repeater, 1500)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = $1`, repeat)
	})

	if found, err := f.worker().fanOutHubPostPage(f.ctx); err != nil || !found {
		t.Fatalf("first commit found=%v err=%v", found, err)
	}
	if got := f.fanOutEvents(repeat); got != "1000" {
		t.Fatalf("events after one commit = %s, want 1000", got)
	}
	f.exec(`UPDATE vetchium.hub_posts
        SET state = 'removed', removed_at = now(), version = version + 1
        WHERE post_id = $1`, repeat)
	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fanOutEvents(repeat); got != "1000" {
		t.Fatalf("events after the undo = %s, want 1000", got)
	}
	if got := f.fanOutDone(repeat); got != "true" {
		t.Fatalf("fanout done = %s", got)
	}
}
