package workers

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/postid"
	"backend/internal/shardtest"
)

func (f *postsFixture) clearFanOutAudit() {
	f.exec(`DELETE FROM vetchium.audit_events WHERE action = 'hub.post.fanned-out'`)
}

// followersIn adds count followers of author who have the number.
func (f *postsFixture) followersIn(author pgtype.UUID, number int32, count int) {
	f.t.Helper()
	f.exec(`INSERT INTO vetchium.hub_relationships
        (local_hub_user_did, remote_hub_user_did, remote_handle,
         is_follower, followed_at, remote_country_shard_id)
        SELECT $1, overlay(gen_random_uuid()::text placing '7' from 15 for 1)::uuid,
            'follower', true, now(), $2
        FROM generate_series(1, $3::int)`, author, number, count)
}

// A post gets one event for each number that has followers, however many
// followers each has, and none for the author's own number, whose readers get
// the entry in the same commit, which ends the fan-out (PST-TL-003).
func TestFanOutHubPostsSendsOneEventForEachFollowerNumberIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	author := f.newUser()
	post := f.newPost(author, false)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = $1`, post)
	})
	f.followersIn(author, 101, 2500)
	f.followersIn(author, 102, 5)
	f.followersIn(author, 105, 1)
	f.followersIn(author, shardtest.Number, 1)
	// A relationship that does not follow names no number.
	f.exec(`INSERT INTO vetchium.hub_relationships
        (local_hub_user_did, remote_hub_user_did, remote_handle,
         remote_country_shard_id)
        VALUES ($1, overlay(gen_random_uuid()::text placing '7' from 15 for 1)::uuid,
            'stranger', 104)`, author)
	reader := f.newUser()
	f.exec(`INSERT INTO vetchium.hub_relationship_copies
        (local_hub_user_did, remote_hub_user_did, remote_handle,
         remote_country_shard_id, follow_state, follow_seq, followed_at)
        VALUES ($1, $2, 'author', 103, 'following', 1, now())`, reader, author)

	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT string_agg(destination_country_shard_id::text, ','
            ORDER BY destination_country_shard_id)
        FROM vetchium.federation_outbox
        WHERE kind = 'hub-timeline-post-added' AND aggregate_id = $1
          AND aggregate_type = 'hub_post'
          AND destination_principal_type = 'country_shard'
          AND destination_principal_did IS NULL`, post); got != "101,102,105" {
		t.Fatalf("destination numbers = %q", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_timeline_entries
        WHERE reader_hub_user_did = $1 AND post_id = $2`, reader, post); got != "1" {
		t.Fatalf("entries of the reader with the author's number = %s", got)
	}
	if got := f.fanOutEvents(post); got != "3" {
		t.Fatalf("events = %s, want 3", got)
	}
	if got := f.fanOutDone(post); got != "true" {
		t.Fatalf("fanout done = %s", got)
	}
	if got := f.auditCounts("hub.post.fanned-out", post); got != "[4]" {
		t.Fatalf("audit counts = %s", got)
	}

	// A second run finds nothing pending and enqueues nothing.
	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fanOutEvents(post); got != "3" {
		t.Fatalf("events after a second run = %s", got)
	}
}

// A post with no followers ends its fan-out without events.
func TestFanOutHubPostsWithoutFollowersSendsNothingIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	author := f.newUser()
	post := f.newPost(author, false)
	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fanOutEvents(post); got != "0" {
		t.Fatalf("events = %s, want 0", got)
	}
	if got := f.fanOutDone(post); got != "true" {
		t.Fatalf("fanout done = %s", got)
	}
	if got := f.auditCounts("hub.post.fanned-out", post); got != "[0]" {
		t.Fatalf("audit counts = %s", got)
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
	f.followersIn(author, 101, 3)

	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.federation_outbox
        WHERE aggregate_id = $1`, post); got != "0" {
		t.Fatalf("events = %s, want 0", got)
	}
	if got := f.fanOutDone(post); got != "true" {
		t.Fatalf("fanout done = %s", got)
	}
	if got := f.auditCounts("hub.post.fanned-out", post); got != "[0]" {
		t.Fatalf("audit counts = %s", got)
	}
}

func (f *postsFixture) fanOutEvents(post string) string {
	f.t.Helper()
	return f.scalar(`SELECT count(*)::text FROM vetchium.federation_outbox
        WHERE kind = 'hub-timeline-post-added' AND aggregate_id = $1`, post)
}

func (f *postsFixture) fanOutDone(post string) string {
	f.t.Helper()
	return f.scalar(`SELECT (NOT EXISTS (SELECT 1 FROM vetchium.hub_post_fanouts
        WHERE post_id = $1))::text`, post)
}

// Each post commits alone: one that fails stays pending and the posts around it
// are done.
func TestFanOutHubPostsCommitsEachPostAloneIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	author := f.newUser()
	f.followersIn(author, 101, 1)
	before, failing, after := f.newPost(author, false),
		f.newPost(author, false), f.newPost(author, false)
	drop := func() {
		f.exec(`DROP TRIGGER IF EXISTS test_fail_fan_out ON vetchium.hub_post_fanouts`)
		f.exec(`DROP FUNCTION IF EXISTS vetchium.test_fail_fan_out()`)
	}
	drop()
	t.Cleanup(func() {
		drop()
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = ANY($1)`,
			[]string{before, failing, after})
	})
	f.exec(`CREATE FUNCTION vetchium.test_fail_fan_out() RETURNS trigger
        LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$`)
	f.exec(`CREATE TRIGGER test_fail_fan_out
        BEFORE DELETE ON vetchium.hub_post_fanouts FOR EACH ROW
        WHEN (OLD.post_id = '` + failing + `')
        EXECUTE FUNCTION vetchium.test_fail_fan_out()`)

	if found, err := f.worker().fanOutHubPostPage(
		f.ctx, shardtest.Number,
	); err == nil || !found {
		t.Fatalf("page = %v, %v", found, err)
	}
	for post, want := range map[string]string{
		before: "true", failing: "false", after: "true",
	} {
		if got := f.fanOutDone(post); got != want {
			t.Errorf("post %s done = %s, want %s", post, got, want)
		}
	}
	if got := f.fanOutEvents(failing); got != "0" {
		t.Errorf("events of the failed post = %s", got)
	}
}

// A run keeps committing while work remains and its budget lasts, with no cap
// on pages, and always finishes one page of at most 100 posts. The budget
// bounds the run.
func TestFanOutHubPostsRunKeepsCommittingWithinItsBudgetIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	author := f.newUser()
	f.followersIn(author, 101, 2)
	posts := []string{}
	for range 2*(hubFanOutOldestPosts+hubFanOutNewestPosts) + 30 {
		posts = append(posts, f.newPost(author, false))
	}
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = ANY($1)`, posts)
	})
	worker := f.worker()
	worker.fanOutBudget = time.Nanosecond
	if err := worker.fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_post_fanouts
        WHERE post_id = ANY($1)`, posts); got != "130" {
		t.Fatalf("pending after an exhausted budget = %s, want 130", got)
	}
	worker.fanOutBudget = time.Minute
	if err := worker.fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.federation_outbox
        WHERE aggregate_id = ANY($1)`, posts); got != "230" {
		t.Fatalf("events after a run with a budget = %s, want 230", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_post_fanouts
        WHERE post_id = ANY($1)`, posts); got != "0" {
		t.Fatalf("pending after a run with a budget = %s", got)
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
	f.followersIn(large, 101, 3)
	posts := []string{}
	for range hubFanOutOldestPosts + hubFanOutNewestPosts + 20 {
		posts = append(posts, f.newPost(large, false))
	}
	small := f.newUser()
	f.followersIn(small, 101, 3)
	newer := f.newPost(small, false)
	posts = append(posts, newer)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = ANY($1)`, posts)
	})

	if found, err := f.worker().fanOutHubPostPage(f.ctx, shardtest.Number); err != nil || !found {
		t.Fatalf("commit = %v, %v", found, err)
	}
	if got := f.fanOutEvents(newer); got != "1" {
		t.Fatalf("newer post events after one commit = %s, want 1", got)
	}
	if got := f.fanOutDone(newer); got != "true" {
		t.Fatalf("newer post done = %s", got)
	}
	// The oldest backlog posts are done too, so none waits for ever.
	if got := f.fanOutDone(posts[0]); got != "true" {
		t.Fatalf("the oldest post done = %s", got)
	}
	// Posts in the middle of the backlog wait for a later commit.
	if got := f.fanOutDone(posts[hubFanOutOldestPosts+5]); got != "false" {
		t.Fatalf("a middle post done = %s, want false", got)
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
            quote_owner_did, quote_owner_address, quote_owner_country_shard_id,
            quote_target_id)
        VALUES ($1, $2, 'repeat', false, 'timeline_post', 'hub_user', $3,
            'owner', 103, $4)`, id, author, owner, original)
	f.exec(`INSERT INTO vetchium.hub_post_fanouts (post_id, created_at)
        VALUES ($1, now())`, id)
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
	f.followersIn(repeater, 101, 2)
	f.followersIn(repeater, 102, 1)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = $1`, repeat)
	})

	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fanOutEvents(repeat); got != "2" {
		t.Fatalf("events = %s, want 2", got)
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
	f.followersIn(owner, 101, 1)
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

// An undone Repeat sends nothing and ends its fan-out (PST-RPT-009).
func TestFanOutHubPostsStopsAnUndoneRepeatIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	repeater, owner := f.newUser(), f.newUser()
	original := f.newPost(owner, false)
	repeat := f.newRepeat(repeater, owner, original)
	f.followersIn(repeater, 101, 3)
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = $1`, repeat)
	})
	f.exec(`UPDATE vetchium.hub_posts
        SET state = 'removed', removed_at = now(), version = version + 1
        WHERE post_id = $1`, repeat)
	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fanOutEvents(repeat); got != "0" {
		t.Fatalf("events after the undo = %s, want 0", got)
	}
	if got := f.fanOutDone(repeat); got != "true" {
		t.Fatalf("fanout done = %s", got)
	}
}

// ART-PUB-007, PST-TL-003: an Article unpublished before its fan-out runs still
// reaches the follower, so a later publish shows it in the entry.
func TestFanOutHubPostsReachesFollowersOfAnUnpublishedArticleIntegration(t *testing.T) {
	fanOutWhileNotLive(t,
		`kind = 'article', body = NULL, state = 'unpublished'`)
}

// MOD-PST-001, PST-TL-003: a post hidden before its fan-out runs still reaches
// the follower, since a restore adds no entry.
func TestFanOutHubPostsReachesFollowersOfAHiddenPostIntegration(t *testing.T) {
	fanOutWhileNotLive(t, `state = 'hidden'`)
}

func fanOutWhileNotLive(t *testing.T, change string) {
	t.Helper()
	f := newPostsFixture(t)
	f.clearFanOutAudit()
	t.Cleanup(f.clearFanOutAudit)
	author, reader := f.newUser(), f.newUser()
	post := f.newPost(author, false)
	f.exec(`UPDATE vetchium.hub_posts SET `+change+` WHERE post_id = $1`, post)
	f.exec(`INSERT INTO vetchium.hub_relationship_copies
        (local_hub_user_did, remote_hub_user_did, remote_handle,
         remote_country_shard_id, follow_state, follow_seq, followed_at)
        VALUES ($1, $2, 'author', $3, 'following', 1, now())`,
		reader, author, shardtest.Number)

	if err := f.worker().fanOutHubPosts(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE vetchium.hub_posts SET state = 'live' WHERE post_id = $1`,
		post)
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_timeline_entries
        WHERE reader_hub_user_did = $1 AND post_id = $2`, reader, post); got != "1" {
		t.Fatalf("entries of the follower = %s, want 1", got)
	}
}
