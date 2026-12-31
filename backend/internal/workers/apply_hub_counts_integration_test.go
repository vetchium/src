package workers

import (
	"strconv"
	"testing"
	"time"

	"backend/internal/postid"
)

func itoa(n int) string { return strconv.Itoa(n) }

func (f *postsFixture) newReplyID() string {
	f.t.Helper()
	id, err := postid.New()
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

// clearCountState drops deltas other tests left, so a test counts only its
// own, and the audit events of earlier runs.
func (f *postsFixture) clearCountState() {
	f.exec(`DELETE FROM vetchium.hub_post_count_deltas`)
	f.exec(`DELETE FROM vetchium.hub_user_count_deltas`)
	f.exec(`DELETE FROM vetchium.audit_events WHERE action = 'hub.counts.applied'`)
}

func (f *postsFixture) postDelta(post, parent string, reply, child, childRow, quote, repeat int) {
	f.t.Helper()
	var parentArg any
	if parent != "" {
		parentArg = parent
	}
	f.exec(`INSERT INTO vetchium.hub_post_count_deltas
        (post_id, parent_reply_id, reply_delta, child_delta, child_row_delta,
         quote_delta, repeat_delta)
        VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		post, parentArg, reply, child, childRow, quote, repeat)
}

func (f *postsFixture) newStructureRow(post, parent string) string {
	f.t.Helper()
	id := f.newReplyID()
	var parentArg any
	if parent != "" {
		parentArg = parent
	}
	f.exec(`INSERT INTO vetchium.hub_post_replies
        (post_id, reply_id, parent_reply_id, author_hub_user_did, author_handle,
         author_country_shard_id, body)
        VALUES ($1, $2, $3, gen_random_uuid(), 'replier', 103, 'a reply')`,
		post, id, parentArg)
	return id
}

func (f *postsFixture) postCounts(post string) string {
	f.t.Helper()
	return f.scalar(`SELECT COALESCE((SELECT reply_count || '/' || quote_count
        || '/' || repeat_count FROM vetchium.hub_post_counters
        WHERE post_id = $1), 'none')`, post)
}

func (f *postsFixture) childCountsOf(post, reply string) string {
	f.t.Helper()
	return f.scalar(`SELECT child_count || '/' || child_row_count
        FROM vetchium.hub_post_replies WHERE post_id = $1 AND reply_id = $2`,
		post, reply)
}

func (f *postsFixture) countEvents() string {
	f.t.Helper()
	return f.scalar(`SELECT count(*)::text FROM vetchium.audit_events
        WHERE action = 'hub.counts.applied'`)
}

// A delta applies once: a second run changes nothing, a hide then an unhide
// nets zero, and the child row count never goes down (PST-RPL-014).
func TestApplyHubCountsAppliesEachDeltaOnceIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearCountState()
	t.Cleanup(f.clearCountState)
	author := f.newUser()
	post := f.newPost(author, false)
	top := f.newStructureRow(post, "")

	// Three replies register, two of them sub-replies of top; one reply is
	// hidden and unhidden; a sub-reply leaves live; a quote and two Repeats.
	f.postDelta(post, "", 1, 0, 0, 0, 0)
	f.postDelta(post, top, 1, 1, 1, 0, 0)
	f.postDelta(post, top, 1, 1, 1, 0, 0)
	f.postDelta(post, top, -1, -1, 0, 0, 0)
	f.postDelta(post, top, 1, 1, 0, 0, 0)
	f.postDelta(post, "", 0, 0, 0, 1, 0)
	f.postDelta(post, "", 0, 0, 0, 0, 1)
	f.postDelta(post, "", 0, 0, 0, 0, 1)
	f.postDelta(post, "", 0, 0, 0, 0, -1)

	if err := f.worker().applyHubCounts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.postCounts(post); got != "3/1/1" {
		t.Fatalf("post counts = %s, want 3/1/1", got)
	}
	if got := f.childCountsOf(post, top); got != "2/2" {
		t.Fatalf("child counts = %s, want 2/2", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_post_count_deltas`); got != "0" {
		t.Fatalf("deltas left = %s", got)
	}
	if got := f.countEvents(); got != "1" {
		t.Fatalf("audit events = %s, want 1", got)
	}
	if got := f.scalar(`SELECT payload->>'post_delta_rows' || ' ' || (payload->>'post_rows')
        || ' ' || (payload->>'parent_reply_rows') || ' ' || actor_type
        || ' ' || (idempotency_key = entity_id)::text
        FROM vetchium.audit_events WHERE action = 'hub.counts.applied'`); got != "9 1 1 worker true" {
		t.Fatalf("audit summary = %s", got)
	}

	// A second run finds no delta, so no count drifts and no event is written.
	if err := f.worker().applyHubCounts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.postCounts(post) + " " + f.childCountsOf(post, top) + " " + f.countEvents(); got != "3/1/1 2/2 1" {
		t.Fatalf("after a second run = %s", got)
	}

	// Hiding then unhiding a sub-reply nets zero, and a sub-reply that leaves
	// live lowers child_count but not child_row_count.
	f.postDelta(post, top, -1, -1, 0, 0, 0)
	f.postDelta(post, top, 1, 1, 0, 0, 0)
	f.postDelta(post, top, -1, -1, 0, 0, 0)
	if err := f.worker().applyHubCounts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.postCounts(post) + " " + f.childCountsOf(post, top); got != "2/1/1 1/2" {
		t.Fatalf("after hide and unhide = %s, want 2/1/1 1/2", got)
	}
}

// A count never goes below zero, and a post that is gone gets no counter row.
func TestApplyHubCountsClampsAtZeroAndSkipsMissingPostsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearCountState()
	t.Cleanup(f.clearCountState)
	author := f.newUser()
	post := f.newPost(author, false)
	f.postDelta(post, "", -1, 0, 0, -1, -1)
	gone := "0123456789abcdefghij0123456789abcdefghij"
	f.postDelta(gone, "", 1, 0, 0, 0, 0)
	if err := f.worker().applyHubCounts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.postCounts(post); got != "0/0/0" {
		t.Fatalf("post counts = %s, want 0/0/0", got)
	}
	if got := f.postCounts(gone); got != "none" {
		t.Fatalf("missing post counts = %s", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_post_count_deltas`); got != "0" {
		t.Fatalf("deltas left = %s", got)
	}
}

// The follower count follows follow and unfollow deltas (PST-FOL-010), and a
// full batch makes the run commit again.
func TestApplyHubCountsAppliesFollowerDeltasAndDrainsBatchesIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearCountState()
	t.Cleanup(f.clearCountState)
	user := f.newUser()
	other := f.newUser()
	rows := hubCountDeltasPerCommit*2 + 7
	f.exec(`INSERT INTO vetchium.hub_user_count_deltas (hub_user_did, follower_delta)
        SELECT $1, 1 FROM generate_series(1, $2::int)`, user, rows)
	f.exec(`INSERT INTO vetchium.hub_user_count_deltas (hub_user_did, follower_delta)
        VALUES ($1, 1), ($1, -1)`, other)
	if err := f.worker().applyHubCounts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT follower_count::text FROM vetchium.hub_user_counters
        WHERE hub_user_did = $1`, user); got != itoa(rows) {
		t.Fatalf("follower count = %s, want %d", got, rows)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_user_count_deltas`); got != "0" {
		t.Fatalf("deltas left = %s", got)
	}
	// The pair of deltas nets zero and leaves no counter row.
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_user_counters
        WHERE hub_user_did = $1`, other); got != "0" {
		t.Fatalf("counter rows of the net-zero user = %s", got)
	}
	// Three batches of 5,000, 5,000, and 9 rows each commit one audit event.
	if got := f.countEvents(); got != "3" {
		t.Fatalf("audit events = %s, want 3", got)
	}

	f.exec(`INSERT INTO vetchium.hub_user_count_deltas (hub_user_did, follower_delta)
        VALUES ($1, -1)`, user)
	if err := f.worker().applyHubCounts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT follower_count::text FROM vetchium.hub_user_counters
        WHERE hub_user_did = $1`, user); got != itoa(rows-1) {
		t.Fatalf("follower count after unfollow = %s, want %d", got, rows-1)
	}
}

// A worker that finds another one applying counts skips its run and leaves
// the deltas for the next one, so two workers never apply them out of order.
func TestApplyHubCountsSkipsWhileAnotherWorkerHoldsTheLockIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearCountState()
	t.Cleanup(f.clearCountState)
	post := f.newPost(f.newUser(), false)
	f.postDelta(post, "", 1, 0, 0, 0, 0)

	holder, err := f.owner.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(f.ctx) }()
	if _, err := holder.Exec(f.ctx, `SELECT pg_advisory_xact_lock(
        hashtextextended('vetchium.hub-count-application', 0))`); err != nil {
		t.Fatal(err)
	}
	if err := f.worker().applyHubCounts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.postCounts(post); got != "none" {
		t.Fatalf("counts while another worker held the lock = %s, want none", got)
	}
	if err := holder.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.worker().applyHubCounts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.postCounts(post); got != "1/0/0" {
		t.Fatalf("counts after the lock was free = %s, want 1/0/0", got)
	}
}

// Delta ids are UUIDv7, which does not follow commit order, so the job deletes
// exactly the rows that it summed: writes that commit while it runs are
// neither lost nor counted twice (CS-TBL-005, PST-RPL-014).
func TestApplyHubCountsLosesNothingBesideConcurrentWritersIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearCountState()
	t.Cleanup(f.clearCountState)
	user := f.newUser()
	post := f.newPost(user, false)
	const writers, changes = 2, 150

	done := make(chan error, writers)
	for range writers {
		go func() {
			for range changes {
				if _, err := f.owner.Exec(f.ctx, `WITH follower AS (
                    INSERT INTO vetchium.hub_user_count_deltas
                        (hub_user_did, follower_delta)
                    VALUES ($1, 1)
                ) INSERT INTO vetchium.hub_post_count_deltas (post_id, quote_delta)
                VALUES ($2, 1)`, user, post); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	for running := writers; running > 0; {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			running--
		default:
			if err := f.worker().applyHubCounts(f.ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := f.worker().applyHubCounts(f.ctx); err != nil {
		t.Fatal(err)
	}
	want := itoa(writers * changes)
	if got := f.scalar(`SELECT follower_count::text FROM vetchium.hub_user_counters
        WHERE hub_user_did = $1`, user); got != want {
		t.Fatalf("follower count = %s, want %s", got, want)
	}
	if got := f.postCounts(post); got != "0/"+want+"/0" {
		t.Fatalf("post counts = %s, want 0/%s/0", got, want)
	}
}

// The cleanup of a removed post locks reply rows in reply_id order. The count
// job locks the parents that it updates in the same order, so the two cannot
// deadlock (PST-RPL-013, PST-RPL-014).
func TestApplyHubCountsLocksParentRepliesInCleanupOrderIntegration(t *testing.T) {
	f := newPostsFixture(t)
	f.clearCountState()
	t.Cleanup(f.clearCountState)
	post := f.newPost(f.newUser(), false)
	first, second := f.newReplyID(), f.newReplyID()
	if first > second {
		first, second = second, first
	}
	// The later id goes in first, so a scan in stored order meets it first.
	for _, id := range []string{second, first} {
		f.exec(`INSERT INTO vetchium.hub_post_replies
            (post_id, reply_id, author_hub_user_did, author_handle,
             author_country_shard_id, body)
            VALUES ($1, $2, gen_random_uuid(), 'replier', 103, 'a reply')`,
			post, id)
		f.postDelta(post, id, 0, 1, 1, 0, 0)
	}

	cleanup, err := f.owner.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cleanup.Rollback(f.ctx) }()
	lock := func(reply, wait string) error {
		_, err := cleanup.Exec(f.ctx, `SELECT 1 FROM vetchium.hub_post_replies
            WHERE post_id = $1 AND reply_id = $2 FOR UPDATE`+wait, post, reply)
		return err
	}
	if err := lock(first, ""); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- f.worker().applyHubCounts(f.ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for f.scalar(`SELECT count(*)::text FROM pg_stat_activity
        WHERE datname = current_database() AND wait_event_type = 'Lock'`) == "0" {
		if time.Now().After(deadline) {
			t.Fatal("the count job did not wait for the locked reply")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := lock(second, " NOWAIT"); err != nil {
		t.Fatalf("the count job holds a later reply while it waits: %v", err)
	}
	if err := cleanup.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first, second} {
		if got := f.childCountsOf(post, id); got != "1/1" {
			t.Fatalf("child counts = %s, want 1/1", got)
		}
	}
}
