package db

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/postid"

	"backend/internal/shardtest"
)

type repliesHarness struct {
	*postsHarness
}

func newRepliesHarness(t *testing.T) *repliesHarness {
	t.Helper()
	return &repliesHarness{newPostsHarness(t)}
}

func (h *repliesHarness) newID() string {
	h.t.Helper()
	id, err := postid.New()
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *repliesHarness) pending(author, owner pgtype.UUID, postID, parent string) (string, pgtype.UUID) {
	h.t.Helper()
	op, err := dbvalue.NewUUID()
	if err != nil {
		h.t.Fatal(err)
	}
	id := h.newID()
	p := pgtype.Text{}
	var parentAuthor pgtype.UUID
	if parent != "" {
		p = pgtype.Text{String: parent, Valid: true}
		parentAuthor = owner
	}
	if n, err := h.q.InsertPendingHubReplyText(h.ctx, sqlc.InsertPendingHubReplyTextParams{
		ReplyID: id, AuthorHubUserDid: author, PostOwnerHubUserDid: owner,
		PostOwnerHandle: "owner", PostOwnerCountryShardID: 101, PostID: postID,
		ParentReplyID: p, ParentAuthorHubUserDid: parentAuthor, OperationID: op, Body: pgtype.Text{String: "hello", Valid: true},
		Since:    pgtype.Timestamptz{Time: time.Now().Add(-24 * time.Hour), Valid: true},
		CapLimit: 500,
	}); err != nil || n != 1 {
		h.t.Fatalf("insert pending reply = %d, %v", n, err)
	}
	return id, op
}

func (h *repliesHarness) copyRow(postID, replyID, parent string, author pgtype.UUID, at time.Time) {
	h.t.Helper()
	p := pgtype.Text{}
	if parent != "" {
		p = pgtype.Text{String: parent, Valid: true}
	}
	row, err := h.q.InsertHubPostReply(h.ctx, sqlc.InsertHubPostReplyParams{
		PostID: postID, ReplyID: replyID, ParentReplyID: p,
		AuthorHubUserDid: author, AuthorHandle: "replier", AuthorCountryShardID: 101,
		Body: pgtype.Text{String: "copy", Valid: true},
	})
	if err != nil || row.Inserted != 1 {
		h.t.Fatalf("insert copy = %+v, %v", row, err)
	}
	if _, err := h.tx.Exec(h.ctx,
		`UPDATE vetchium.hub_post_replies SET created_at = $3 WHERE post_id = $1 AND reply_id = $2`,
		postID, replyID, at); err != nil {
		h.t.Fatal(err)
	}
}

func (h *repliesHarness) textState(id string) string {
	h.t.Helper()
	var s string
	if err := h.tx.QueryRow(h.ctx,
		`SELECT state::text FROM vetchium.hub_reply_texts WHERE reply_id = $1`, id).Scan(&s); err != nil {
		h.t.Fatal(err)
	}
	return s
}

func TestHubReplyTextSettleAndDelete(t *testing.T) {
	h := newRepliesHarness(t)
	author, owner := h.user("replier"), h.user("owner")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")

	id, op := h.pending(author, owner, postID, "")
	n, err := h.q.SettleHubReplyTextLive(h.ctx, sqlc.SettleHubReplyTextLiveParams{OperationID: op})
	if err != nil || n != 1 || h.textState(id) != "live" {
		t.Fatalf("settle = %d, %v, state %s", n, err, h.textState(id))
	}
	var hasOp bool
	if err := h.tx.QueryRow(h.ctx,
		`SELECT operation_id IS NOT NULL FROM vetchium.hub_reply_texts WHERE reply_id = $1`, id).Scan(&hasOp); err != nil || hasOp {
		t.Fatalf("operation id kept: %v, %v", hasOp, err)
	}
	if n, _ := h.q.SettleHubReplyTextLive(h.ctx, sqlc.SettleHubReplyTextLiveParams{OperationID: op}); n != 0 {
		t.Fatalf("second settle changed %d rows", n)
	}

	id2, op2 := h.pending(author, owner, postID, "")
	if n, err := h.q.DeletePendingHubReplyText(h.ctx, op2); err != nil || n != 1 {
		t.Fatalf("delete pending = %d, %v", n, err)
	}
	if n, _ := h.q.DeletePendingHubReplyText(h.ctx, op); n != 0 {
		t.Fatalf("delete of a settled reply changed %d rows", n)
	}
	if h.textState(id) != "live" {
		t.Fatal("live reply was deleted")
	}
	_ = id2
}

func TestHubReplyTextEditRemoveAndCap(t *testing.T) {
	h := newRepliesHarness(t)
	author, owner := h.user("replier"), h.user("owner")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")
	id, op := h.pending(author, owner, postID, "")
	if _, err := h.q.SettleHubReplyTextLive(h.ctx, sqlc.SettleHubReplyTextLiveParams{OperationID: op}); err != nil {
		t.Fatal(err)
	}

	// The cap is counted inside the insert, with no lock (PST-RPL-001).
	capped, err := h.q.InsertPendingHubReplyText(h.ctx, sqlc.InsertPendingHubReplyTextParams{
		ReplyID: h.newID(), AuthorHubUserDid: author, PostOwnerHubUserDid: owner,
		PostOwnerHandle: "owner", PostOwnerCountryShardID: 101, PostID: postID,
		OperationID: op, Body: pgtype.Text{String: "again", Valid: true},
		Since:    pgtype.Timestamptz{Time: time.Now().Add(-24 * time.Hour), Valid: true},
		CapLimit: 1,
	})
	if err != nil || capped != 0 {
		t.Fatalf("insert at the cap = %d, %v", capped, err)
	}

	edit := func(revision int32) sqlc.EditHubReplyTextRow {
		row, err := h.q.EditHubReplyText(h.ctx, sqlc.EditHubReplyTextParams{
			ReplyID: id, AuthorHubUserDid: author, Revision: revision,
			Body: pgtype.Text{String: "edited", Valid: true}, TenantID: "tenant-a",
		})
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	if row := edit(2); row.UpdatedRows != 0 {
		t.Fatalf("stale revision updated %d rows", row.UpdatedRows)
	}
	row := edit(1)
	if row.UpdatedRows != 1 || row.KeptRows != 1 || row.AuditRows != 1 || row.NewRevision != 2 || row.NewVersion != 2 {
		t.Fatalf("edit = %+v", row)
	}

	rm, err := h.q.RemoveHubReplyText(h.ctx, sqlc.RemoveHubReplyTextParams{
		ReplyID: id, AuthorHubUserDid: author, TenantID: "tenant-a",
	})
	if err != nil || rm.RemovedRows != 1 || rm.AuditRows != 1 || rm.NewVersion != 3 {
		t.Fatalf("remove = %+v, %v", rm, err)
	}
	var revisions int
	var bodyNull bool
	if err := h.tx.QueryRow(h.ctx,
		`SELECT (SELECT count(*) FROM vetchium.hub_reply_revisions WHERE reply_id = $1),
                (SELECT body IS NULL FROM vetchium.hub_reply_texts WHERE reply_id = $1)`, id).Scan(&revisions, &bodyNull); err != nil || revisions != 0 || !bodyNull {
		t.Fatalf("after remove: revisions %d, body null %v, %v", revisions, bodyNull, err)
	}
	if row := edit(2); row.UpdatedRows != 0 {
		t.Fatalf("edit of a removed reply updated %d rows", row.UpdatedRows)
	}
}

func TestHubRepliesParentMustShareThePost(t *testing.T) {
	h := newRepliesHarness(t)
	owner, replier := h.user("owner"), h.user("replier")
	h.setPlan(owner, "hub-silver-tier")
	postA, _ := h.create(owner, "a")
	postB, _ := h.create(owner, "b")
	parent := h.newID()
	h.copyRow(postA, parent, "", replier, time.Now())

	row, err := h.q.InsertHubPostReply(h.ctx, sqlc.InsertHubPostReplyParams{
		PostID: postB, ReplyID: h.newID(), ParentReplyID: pgtype.Text{String: parent, Valid: true},
		AuthorHubUserDid: replier, AuthorHandle: "replier", AuthorCountryShardID: 101,
		Body: pgtype.Text{String: "x", Valid: true},
	})
	if err != nil || row.Inserted != 0 || row.ParentLive || !row.PostLive {
		t.Fatalf("a parent in another post was accepted: %+v, %v", row, err)
	}
}

func TestHubPostReplyThreadOrderAndKeyset(t *testing.T) {
	h := newRepliesHarness(t)
	owner, replier := h.user("owner"), h.user("replier")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")
	base := time.Now().Add(-time.Hour)

	var tops []string
	for i := 0; i < 3; i++ {
		id := h.newID()
		tops = append(tops, id)
		h.copyRow(postID, id, "", replier, base.Add(time.Duration(i)*time.Minute))
	}
	var kids []string
	for i := 0; i < 3; i++ {
		id := h.newID()
		kids = append(kids, id)
		h.copyRow(postID, id, tops[0], replier, base.Add(time.Duration(10+i)*time.Minute))
	}

	page := func(parent string, after pgtype.Timestamptz, afterID string, limit int32) []sqlc.ListHubPostRepliesRow {
		p := pgtype.Text{}
		if parent != "" {
			p = pgtype.Text{String: parent, Valid: true}
		}
		a := pgtype.Text{}
		if afterID != "" {
			a = pgtype.Text{String: afterID, Valid: true}
		}
		rows, err := h.q.ListHubPostReplies(h.ctx, sqlc.ListHubPostRepliesParams{
			PostID: postID, ParentReplyID: p, AfterCreatedAt: after, AfterReplyID: a, PageLimit: limit,
		})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}

	first := page("", pgtype.Timestamptz{}, "", 2)
	if len(first) != 2 || first[0].ReplyID != tops[0] || first[1].ReplyID != tops[1] {
		t.Fatalf("first top page = %+v", first)
	}
	second := page("", first[1].CreatedAt, first[1].ReplyID, 2)
	if len(second) != 1 || second[0].ReplyID != tops[2] {
		t.Fatalf("second top page = %+v", second)
	}
	sub := page(tops[0], pgtype.Timestamptz{}, "", 10)
	if len(sub) != 3 || sub[0].ReplyID != kids[0] || sub[2].ReplyID != kids[2] {
		t.Fatalf("children = %+v", sub)
	}
	subNext := page(tops[0], sub[0].CreatedAt, sub[0].ReplyID, 10)
	if len(subNext) != 2 || subNext[0].ReplyID != kids[1] {
		t.Fatalf("children after first = %+v", subNext)
	}
}

func TestHubPostReplyCountRuleAndCopy(t *testing.T) {
	h := newRepliesHarness(t)
	owner, replier := h.user("owner"), h.user("replier")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")
	top, kid := h.newID(), h.newID()
	h.copyRow(postID, top, "", replier, time.Now())
	h.copyRow(postID, kid, top, replier, time.Now())

	adjust := func(reply, child, rows int32) {
		t.Helper()
		if err := h.q.InsertHubPostReplyDelta(h.ctx, sqlc.InsertHubPostReplyDeltaParams{
			PostID: postID, ParentReplyID: pgtype.Text{String: top, Valid: true},
			ReplyDelta: reply, ChildDelta: child, ChildRowDelta: rows,
		}); err != nil {
			t.Fatal(err)
		}
	}
	adjust(1, 1, 1)
	hid, err := h.q.SetHubPostReplyState(h.ctx, sqlc.SetHubPostReplyStateParams{
		PostID: postID, ReplyID: kid, NewState: sqlc.VetchiumHubPostReplyStateHiddenByOwner,
	})
	if err != nil || hid.OldState != sqlc.VetchiumHubPostReplyStateLive {
		t.Fatalf("hide = %+v, %v", hid, err)
	}
	// A repeat reports no change, so the handler writes no audit event.
	again, err := h.q.SetHubPostReplyState(h.ctx, sqlc.SetHubPostReplyStateParams{
		PostID: postID, ReplyID: kid, NewState: sqlc.VetchiumHubPostReplyStateHiddenByOwner,
	})
	if err != nil || again.OldState != sqlc.VetchiumHubPostReplyStateHiddenByOwner ||
		again.NewState != sqlc.VetchiumHubPostReplyStateHiddenByOwner {
		t.Fatalf("repeat hide = %+v, %v", again, err)
	}
	adjust(-1, -1, -1)
	if _, err := h.q.ApplyHubPostCountDeltas(h.ctx,
		sqlc.ApplyHubPostCountDeltasParams{CountryShardID: shardtest.Number, Batch: 1000}); err != nil {
		t.Fatal(err)
	}
	var postCount, child, rows int32
	if err := h.tx.QueryRow(h.ctx, `SELECT
        (SELECT COALESCE(max(reply_count), 0) FROM vetchium.hub_post_counters WHERE post_id = $1),
        (SELECT child_count FROM vetchium.hub_post_replies WHERE post_id = $1 AND reply_id = $2),
        (SELECT child_row_count FROM vetchium.hub_post_replies WHERE post_id = $1 AND reply_id = $2)`,
		postID, top).Scan(&postCount, &child, &rows); err != nil {
		t.Fatal(err)
	}
	if postCount != 0 || child != 0 || rows != 1 {
		t.Fatalf("counts = %d, %d, %d; the child row count must stay 1", postCount, child, rows)
	}

	if n, err := h.q.UpdateHubPostReplyCopy(h.ctx, sqlc.UpdateHubPostReplyCopyParams{
		PostID: postID, ReplyID: kid, Body: pgtype.Text{String: "edited", Valid: true}, Revision: 2,
	}); err != nil || n != 1 {
		t.Fatalf("update copy = %d, %v", n, err)
	}
	cleared, err := h.q.ClearHubPostReplyCopy(h.ctx, sqlc.ClearHubPostReplyCopyParams{PostID: postID, ReplyID: kid})
	if err != nil || cleared.OldState != sqlc.VetchiumHubPostReplyStateHiddenByOwner {
		t.Fatalf("clear = %+v, %v", cleared, err)
	}
	if n, err := h.q.UpdateHubPostReplyCopy(h.ctx, sqlc.UpdateHubPostReplyCopyParams{
		PostID: postID, ReplyID: kid, Body: pgtype.Text{String: "late", Valid: true}, Revision: 3,
	}); err != nil || n != 0 {
		t.Fatalf("copy update of an author_removed row = %d, %v", n, err)
	}
	if _, err := h.q.SetHubPostReplyState(h.ctx, sqlc.SetHubPostReplyStateParams{
		PostID: postID, ReplyID: kid, NewState: sqlc.VetchiumHubPostReplyStateLive,
	}); err == nil {
		t.Fatal("unhide of an author_removed row changed it")
	}
	if _, err := h.q.ClearHubPostReplyCopy(h.ctx, sqlc.ClearHubPostReplyCopyParams{PostID: postID, ReplyID: kid}); err == nil {
		t.Fatal("second clear changed a row")
	}
}

func TestHubRepliesPostRemovedMarksOnlyPendingAndLive(t *testing.T) {
	h := newRepliesHarness(t)
	author, owner := h.user("replier"), h.user("owner")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")

	pend, _ := h.pending(author, owner, postID, "")
	live, op := h.pending(author, owner, postID, "")
	if _, err := h.q.SettleHubReplyTextLive(h.ctx, sqlc.SettleHubReplyTextLiveParams{OperationID: op}); err != nil {
		t.Fatal(err)
	}
	gone, op3 := h.pending(author, owner, postID, "")
	if _, err := h.q.SettleHubReplyTextLive(h.ctx, sqlc.SettleHubReplyTextLiveParams{OperationID: op3}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.q.RemoveHubReplyText(h.ctx, sqlc.RemoveHubReplyTextParams{
		ReplyID: gone, AuthorHubUserDid: author, TenantID: "tenant-a",
	}); err != nil {
		t.Fatal(err)
	}

	n, err := h.q.MarkHubRepliesPostRemoved(h.ctx, sqlc.MarkHubRepliesPostRemovedParams{
		AuthorHubUserDid: author, PostOwnerHubUserDid: owner, PostID: postID,
	})
	if err != nil || n != 2 {
		t.Fatalf("marked = %d, %v", n, err)
	}
	if h.textState(pend) != "post_removed" || h.textState(live) != "post_removed" || h.textState(gone) != "removed" {
		t.Fatalf("states = %s, %s, %s", h.textState(pend), h.textState(live), h.textState(gone))
	}
	tab, err := h.q.ListHubReplyTextsByAuthor(h.ctx, sqlc.ListHubReplyTextsByAuthorParams{
		AuthorHubUserDid: author, PageLimit: 10,
	})
	if err != nil || len(tab) != 2 {
		t.Fatalf("tab = %d rows, %v", len(tab), err)
	}
	for _, r := range tab {
		if r.Body.Valid {
			t.Fatalf("post_removed row %s returned words", r.ReplyID)
		}
	}
	if n, err := h.q.DeleteHubReplyTextsByIDs(h.ctx, sqlc.DeleteHubReplyTextsByIDsParams{
		ReplyIds: []string{pend, live}, TenantID: "tenant-a",
	}); err != nil || len(n) != 0 {
		t.Fatalf("reaper deleted %d non-pending rows, %v", len(n), err)
	}
}

func TestHubReplyReaperDeletesExpiredPending(t *testing.T) {
	h := newRepliesHarness(t)
	author, owner := h.user("replier"), h.user("owner")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")
	id, op := h.pending(author, owner, postID, "")
	other, _ := h.pending(author, owner, postID, "")

	cmd, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.tx.Exec(h.ctx, `INSERT INTO vetchium.federation_operations
        (operation_id, command_id, kind, target_authority, aggregate_id,
         owner_principal_type, owner_principal_id, idempotency_key,
         request_digest, payload_bytes, created_at, updated_at, expires_at,
         authority_principal_type, authority_principal_did)
        VALUES ($1, $2, 'hub-post-reply-register', 'tenant', $3, 'hub_user', $4,
                'k', sha256('x'), '\x7b7d', now() - interval '2 hours',
                now() - interval '2 hours', now() - interval '1 hour',
                'hub_user', $5)`, op, cmd, id, dbvalue.FormatUUID(author), owner); err != nil {
		t.Fatal(err)
	}
	expired, err := h.q.ListExpiredPendingHubReplyTexts(h.ctx,
		sqlc.ListExpiredPendingHubReplyTextsParams{CountryShardID: shardtest.Number, PageLimit: 10})
	if err != nil || len(expired) != 1 || expired[0].ReplyID != id {
		t.Fatalf("expired = %+v, %v", expired, err)
	}
	del, err := h.q.DeleteHubReplyTextsByIDs(h.ctx, sqlc.DeleteHubReplyTextsByIDsParams{
		ReplyIds: []string{id}, TenantID: "tenant-a",
	})
	// The reaper tells the owner's tenant with these fields (PST-RPL-009).
	if err != nil || len(del) != 1 || del[0].AuditRows != 1 ||
		del[0].ReplyID != id || del[0].PostID != postID ||
		del[0].AuthorHubUserDid != author || del[0].PostOwnerHubUserDid != owner {
		t.Fatalf("reap = %+v, %v", del, err)
	}
	if h.textState(other) != "pending" {
		t.Fatal("an unexpired pending reply changed")
	}
}

func TestHubPostCleanupAuthorKeyset(t *testing.T) {
	h := newRepliesHarness(t)
	owner := h.user("owner")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")
	live, _ := h.create(owner, "kept")

	const authors = 205
	for i := 0; i < authors; i++ {
		a := h.user("a")
		// Two replies by each author give one distinct row for each.
		h.copyRow(postID, h.newID(), "", a, time.Now())
		h.copyRow(postID, h.newID(), "", a, time.Now())
	}
	h.copyRow(live, h.newID(), "", h.user("b"), time.Now())
	// A chain three deep: cleanup must delete a child before its parent.
	chainAuthor := h.user("chain")
	top, mid := h.newID(), h.newID()
	h.copyRow(postID, top, "", chainAuthor, time.Now())
	h.copyRow(postID, mid, top, chainAuthor, time.Now())
	h.copyRow(postID, h.newID(), mid, chainAuthor, time.Now())

	if got, err := h.q.ListRemovedHubPostsForCleanup(h.ctx,
		sqlc.ListRemovedHubPostsForCleanupParams{CountryShardID: shardtest.Number, PageLimit: 10}); err != nil || len(got) != 0 {
		t.Fatalf("cleanup list before removal = %d, %v", len(got), err)
	}
	if _, err := h.tx.Exec(h.ctx,
		`UPDATE vetchium.hub_posts SET state = 'removed', body = NULL, removed_at = now() WHERE post_id = $1`,
		postID); err != nil {
		t.Fatal(err)
	}
	// Cleanup waits longer than the statement timeout (PST-RPL-013).
	if got, err := h.q.ListRemovedHubPostsForCleanup(h.ctx,
		sqlc.ListRemovedHubPostsForCleanupParams{CountryShardID: shardtest.Number, PageLimit: 10}); err != nil || len(got) != 0 {
		t.Fatalf("cleanup list right after removal = %d, %v", len(got), err)
	}
	if _, err := h.tx.Exec(h.ctx,
		`UPDATE vetchium.hub_posts SET removed_at = now() - interval '2 minutes' WHERE post_id = $1`,
		postID); err != nil {
		t.Fatal(err)
	}
	got, err := h.q.ListRemovedHubPostsForCleanup(h.ctx,
		sqlc.ListRemovedHubPostsForCleanupParams{CountryShardID: shardtest.Number, PageLimit: 10})
	if err != nil || len(got) != 1 || got[0].PostID != postID {
		t.Fatalf("cleanup list = %+v, %v", got, err)
	}

	seen := map[string]bool{}
	var after pgtype.UUID
	pages := 0
	for {
		page, err := h.q.ListHubPostReplyAuthors(h.ctx, sqlc.ListHubPostReplyAuthorsParams{
			PostID: postID, AfterAuthorHubUserDid: after, PageLimit: 100,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		pages++
		for _, a := range page {
			key := dbvalue.FormatUUID(a.AuthorHubUserDid)
			if seen[key] {
				t.Fatalf("author %s listed twice", key)
			}
			seen[key] = true
		}
		after = page[len(page)-1].AuthorHubUserDid
	}
	if len(seen) != authors+1 || pages != 3 {
		t.Fatalf("authors = %d in %d pages, want %d in 3", len(seen), pages, authors+1)
	}

	var deleted int64
	for steps := 0; ; steps++ {
		if steps > 20 {
			t.Fatal("leaf deletion did not end")
		}
		n, err := h.q.DeleteHubPostReplyLeaves(h.ctx, sqlc.DeleteHubPostReplyLeavesParams{
			PostID: postID, Batch: 100,
		})
		if err != nil {
			t.Fatal(err)
		}
		if n > 100 {
			t.Fatalf("one batch deleted %d rows", n)
		}
		if n == 0 {
			break
		}
		deleted += n
	}
	if deleted != 2*authors+3 {
		t.Fatalf("deleted = %d, want %d", deleted, 2*authors+3)
	}
	if n, err := h.q.MarkHubPostCleanupDone(h.ctx, postID); err != nil || n != 1 {
		t.Fatalf("mark done = %d, %v", n, err)
	}
	if got, _ := h.q.ListRemovedHubPostsForCleanup(h.ctx,
		sqlc.ListRemovedHubPostsForCleanupParams{CountryShardID: shardtest.Number, PageLimit: 10}); len(got) != 0 {
		t.Fatalf("cleanup list after done = %d", len(got))
	}
}

func TestHubReplyTextKeepsTheParentAuthorWithTheParent(t *testing.T) {
	h := newRepliesHarness(t)
	author, owner := h.user("replier"), h.user("owner")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")
	topID, _ := h.pending(author, owner, postID, "")
	_, _ = h.pending(author, owner, postID, topID)

	var stored pgtype.UUID
	if err := h.tx.QueryRow(h.ctx,
		`SELECT parent_author_hub_user_did FROM vetchium.hub_reply_texts
         WHERE parent_reply_id = $1`, topID).Scan(&stored); err != nil || stored != owner {
		t.Fatalf("parent author = %v, %v", stored, err)
	}
	// A parent without its author, or an author without a parent, is refused.
	for name, query := range map[string]string{
		"parent only": `UPDATE vetchium.hub_reply_texts SET parent_author_hub_user_did = NULL
            WHERE parent_reply_id = $1`,
		"author only": `UPDATE vetchium.hub_reply_texts SET parent_author_hub_user_did = post_owner_hub_user_did
            WHERE reply_id = $1`,
	} {
		sp, err := h.tx.Begin(h.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sp.Exec(h.ctx, query, topID); err == nil {
			t.Errorf("%s accepted", name)
		}
		_ = sp.Rollback(h.ctx)
	}
}

func TestHubPostSubRepliesAreRankedPerParentInOneRead(t *testing.T) {
	h := newRepliesHarness(t)
	owner, replier, hider, stranger := h.user("owner"), h.user("replier"),
		h.user("hider"), h.user("stranger")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")
	base := time.Now().Add(-time.Hour)

	tops := []string{h.newID(), h.newID(), h.newID()}
	for i, id := range tops {
		h.copyRow(postID, id, "", replier, base.Add(time.Duration(i)*time.Minute))
	}
	// Under tops[0]: live, hidden (by hider), removed, live, live.
	kids := make([]string, 5)
	for i := range kids {
		kids[i] = h.newID()
		author := replier
		if i == 1 {
			author = hider
		}
		h.copyRow(postID, kids[i], tops[0], author, base.Add(time.Duration(10+i)*time.Minute))
	}
	// Under tops[1]: one live. tops[2] has none.
	lone := h.newID()
	h.copyRow(postID, lone, tops[1], replier, base.Add(30*time.Minute))
	for id, state := range map[string]string{
		kids[1]: "hidden_by_owner", kids[2]: "author_removed",
	} {
		query := `UPDATE vetchium.hub_post_replies SET state = $3::vetchium.hub_post_reply_state WHERE post_id = $1 AND reply_id = $2`
		if state == "author_removed" {
			query = `UPDATE vetchium.hub_post_replies SET state = 'author_removed', body = NULL WHERE post_id = $1 AND reply_id = $2`
		}
		args := []any{postID, id}
		if state != "author_removed" {
			args = append(args, state)
		}
		if _, err := h.tx.Exec(h.ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}

	read := func(viewer pgtype.UUID, per int32) map[string][]string {
		rows, err := h.q.ListHubPostSubReplies(h.ctx, sqlc.ListHubPostSubRepliesParams{
			PostID: postID, ParentReplyIds: tops, ViewerHubUserDid: viewer,
			OwnerHubUserDid: owner, PerParent: per,
		})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][]string{}
		for _, row := range rows {
			got[row.ParentReplyID.String] = append(got[row.ParentReplyID.String], row.ReplyID)
		}
		return got
	}
	same := func(name string, got, want []string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s = %v, want %v", name, got, want)
			}
		}
	}

	// A stranger sees neither the hidden nor the removed row, and the limit
	// counts only the rows shown.
	got := read(stranger, 2)
	same("stranger first two", got[tops[0]], []string{kids[0], kids[3]})
	same("stranger second parent", got[tops[1]], []string{lone})
	if len(got[tops[2]]) != 0 {
		t.Fatalf("a parent without sub-replies has %v", got[tops[2]])
	}
	same("stranger limit 3", read(stranger, 3)[tops[0]], []string{kids[0], kids[3], kids[4]})
	same("limit 1", read(stranger, 1)[tops[0]], []string{kids[0]})
	// The hidden row's author and the post owner see it.
	same("hider", read(hider, 2)[tops[0]], []string{kids[0], kids[1]})
	same("owner", read(owner, 3)[tops[0]], []string{kids[0], kids[1], kids[3]})
}

func TestHubPostNewestSubRepliesAreNewestFirstPerParentInOneRead(t *testing.T) {
	h := newRepliesHarness(t)
	owner, replier, hider, stranger := h.user("owner"), h.user("replier"),
		h.user("hider"), h.user("stranger")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")
	base := time.Now().Add(-time.Hour)

	tops := []string{h.newID(), h.newID()}
	for i, id := range tops {
		h.copyRow(postID, id, "", replier, base.Add(time.Duration(i)*time.Minute))
	}
	// Under tops[0], oldest to newest: live, live, hidden (by hider), live.
	kids := make([]string, 4)
	for i := range kids {
		kids[i] = h.newID()
		author := replier
		if i == 2 {
			author = hider
		}
		h.copyRow(postID, kids[i], tops[0], author, base.Add(time.Duration(10+i)*time.Minute))
	}
	lone := h.newID()
	h.copyRow(postID, lone, tops[1], replier, base.Add(30*time.Minute))
	if _, err := h.tx.Exec(h.ctx,
		`UPDATE vetchium.hub_post_replies SET state = 'hidden_by_owner' WHERE post_id = $1 AND reply_id = $2`,
		postID, kids[2]); err != nil {
		t.Fatal(err)
	}

	read := func(viewer pgtype.UUID, per int32) map[string][]string {
		rows, err := h.q.ListHubPostNewestSubReplies(h.ctx,
			sqlc.ListHubPostNewestSubRepliesParams{
				PostID: postID, ParentReplyIds: tops, ViewerHubUserDid: viewer,
				OwnerHubUserDid: owner, PerParent: per,
			})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][]string{}
		for _, row := range rows {
			got[row.ParentReplyID.String] = append(got[row.ParentReplyID.String], row.ReplyID)
		}
		return got
	}
	same := func(name string, got, want []string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s = %v, want %v", name, got, want)
			}
		}
	}

	// A stranger does not see the hidden row, so the 2 newest shown rows
	// are the fourth and the second, newest first.
	got := read(stranger, 2)
	same("stranger newest two", got[tops[0]], []string{kids[3], kids[1]})
	same("stranger second parent", got[tops[1]], []string{lone})
	same("limit 1", read(stranger, 1)[tops[0]], []string{kids[3]})
	// The hidden row's author and the post owner see it in place.
	same("hider", read(hider, 2)[tops[0]], []string{kids[3], kids[2]})
	same("owner", read(owner, 3)[tops[0]], []string{kids[3], kids[2], kids[1]})
	// The oldest query keeps returning the oldest first.
	oldest, err := h.q.ListHubPostSubReplies(h.ctx, sqlc.ListHubPostSubRepliesParams{
		PostID: postID, ParentReplyIds: tops, ViewerHubUserDid: stranger,
		OwnerHubUserDid: owner, PerParent: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(oldest) < 2 || oldest[0].ReplyID != kids[0] || oldest[1].ReplyID != kids[1] {
		t.Fatalf("oldest two = %v", oldest)
	}
}

func TestHubPostReplyTargetIsStoredWithTheHandle(t *testing.T) {
	h := newRepliesHarness(t)
	owner, replier := h.user("owner"), h.user("replier")
	h.setPlan(owner, "hub-silver-tier")
	postID, _ := h.create(owner, "post")
	top, sub, answer := h.newID(), h.newID(), h.newID()
	h.copyRow(postID, top, "", replier, time.Now().Add(-time.Hour))
	h.copyRow(postID, sub, top, replier, time.Now().Add(-50*time.Minute))
	row, err := h.q.InsertHubPostReply(h.ctx, sqlc.InsertHubPostReplyParams{
		PostID: postID, ReplyID: answer,
		ParentReplyID:    pgtype.Text{String: top, Valid: true},
		ReplyToReplyID:   pgtype.Text{String: sub, Valid: true},
		ReplyToHandle:    pgtype.Text{String: "replier", Valid: true},
		AuthorHubUserDid: owner, AuthorHandle: "owner", AuthorCountryShardID: 101,
		Body: pgtype.Text{String: "answer", Valid: true},
	})
	if err != nil || row.Inserted != 1 {
		t.Fatalf("insert answer = %+v, %v", row, err)
	}
	rows, err := h.q.ListHubPostReplies(h.ctx, sqlc.ListHubPostRepliesParams{
		PostID: postID, ParentReplyID: pgtype.Text{String: top, Valid: true},
		PageLimit: 10,
	})
	if err != nil || len(rows) != 2 || rows[0].ReplyToHandle.Valid ||
		rows[1].ReplyToHandle.String != "replier" {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	// A target needs its handle and a parent.
	for name, query := range map[string]string{
		"target without a handle": `UPDATE vetchium.hub_post_replies
            SET reply_to_handle = NULL WHERE reply_id = $1 AND $2::text IS NOT NULL`,
		"target on a top-level reply": `UPDATE vetchium.hub_post_replies
            SET reply_to_reply_id = $2, reply_to_handle = 'x' WHERE reply_id = $1`,
	} {
		sp, err := h.tx.Begin(h.ctx)
		if err != nil {
			t.Fatal(err)
		}
		reply := answer
		if name == "target on a top-level reply" {
			reply = top
		}
		if _, err := sp.Exec(h.ctx, query, reply, sub); err == nil {
			t.Errorf("%s accepted", name)
		}
		_ = sp.Rollback(h.ctx)
	}
}
