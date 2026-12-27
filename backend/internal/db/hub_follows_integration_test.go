package db

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"

	"backend/internal/shardtest"
)

func (h *blocksHarness) ensureRelationship(local, remote pgtype.UUID, handle string) {
	h.t.Helper()
	if err := h.q.EnsureHubRelationship(h.ctx, sqlc.EnsureHubRelationshipParams{
		LocalHubUserDid: local, RemoteHubUserDid: remote,
		RemoteHandle: handle, RemoteTenantID: "tenant-b",
	}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *blocksHarness) ensureCopy(local, remote pgtype.UUID, handle string) {
	h.t.Helper()
	if err := h.q.EnsureHubRelationshipCopy(h.ctx, sqlc.EnsureHubRelationshipCopyParams{
		LocalHubUserDid: local, RemoteHubUserDid: remote,
		RemoteHandle: handle, RemoteTenantID: "tenant-b",
	}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *blocksHarness) setCopy(local, remote pgtype.UUID, state string, seq int64, at *time.Time) {
	h.t.Helper()
	followedAt := pgtype.Timestamptz{}
	if at != nil {
		followedAt = pgtype.Timestamptz{Time: *at, Valid: true}
	}
	if err := h.q.SetHubRelationshipCopyFollow(h.ctx, sqlc.SetHubRelationshipCopyFollowParams{
		LocalHubUserDid: local, RemoteHubUserDid: remote,
		FollowState: sqlc.VetchiumHubFollowState(state), FollowSeq: seq, FollowedAt: followedAt,
	}); err != nil {
		h.t.Fatal(err)
	}
}

func TestSetHubFollowerIgnoresLowerSequenceAndCounts(t *testing.T) {
	h := newBlocksHarness(t)
	a, b := h.user("fol-a1"), h.user("fol-b1")
	h.ensureRelationship(a, b, "fol-b1")
	lock, err := h.q.LockHubRelationship(h.ctx, sqlc.LockHubRelationshipParams{
		LocalHubUserDid: a, RemoteHubUserDid: b})
	if err != nil || lock.IsFollower || lock.FollowerSeq != 0 || lock.Version != 1 {
		t.Fatalf("lock = %+v, %v", lock, err)
	}
	set := func(seq int64) sqlc.SetHubFollowerRow {
		row, err := h.q.SetHubFollower(h.ctx, sqlc.SetHubFollowerParams{
			LocalHubUserDid: a, RemoteHubUserDid: b, FollowerSeq: seq,
			RemoteHandle: "fol-b1", RemoteTenantID: "tenant-b",
			RemoteCountryShardID: 101})
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	if row := set(2); row.UpdatedRows != 1 || !row.BecameFollower {
		t.Fatalf("first follow = %+v", row)
	}
	if err := h.q.InsertHubFollowerDelta(h.ctx, sqlc.InsertHubFollowerDeltaParams{
		HubUserDid: a, Delta: 1}); err != nil {
		t.Fatal(err)
	}
	for _, seq := range []int64{1, 2} {
		if row := set(seq); row.UpdatedRows != 0 || row.BecameFollower {
			t.Fatalf("seq %d changed the row: %+v", seq, row)
		}
	}
	if row := set(3); row.UpdatedRows != 1 || row.BecameFollower {
		t.Fatalf("higher repeat = %+v", row)
	}
	if _, err := h.q.ApplyHubUserCountDeltas(h.ctx,
		sqlc.ApplyHubUserCountDeltasParams{CountryShardID: shardtest.Number, Batch: 1000}); err != nil {
		t.Fatal(err)
	}
	count, err := h.q.GetHubFollowerCount(h.ctx, a)
	if err != nil || count != 1 {
		t.Fatalf("follower count = %d, %v", count, err)
	}
	clear, err := h.q.ClearHubFollower(h.ctx, sqlc.ClearHubFollowerParams{
		LocalHubUserDid: a, RemoteHubUserDid: b, FollowerSeq: 3})
	if err != nil || clear.UpdatedRows != 0 || clear.WasFollower {
		t.Fatalf("clear at the same seq = %+v, %v", clear, err)
	}
	clear, err = h.q.ClearHubFollower(h.ctx, sqlc.ClearHubFollowerParams{
		LocalHubUserDid: a, RemoteHubUserDid: b, FollowerSeq: 4})
	if err != nil || clear.UpdatedRows != 1 || !clear.WasFollower {
		t.Fatalf("clear = %+v, %v", clear, err)
	}
	if err := h.q.InsertHubFollowerDelta(h.ctx, sqlc.InsertHubFollowerDeltaParams{
		HubUserDid: a, Delta: -1}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.q.ApplyHubUserCountDeltas(h.ctx,
		sqlc.ApplyHubUserCountDeltasParams{CountryShardID: shardtest.Number, Batch: 1000}); err != nil {
		t.Fatal(err)
	}
	if count, err = h.q.GetHubFollowerCount(h.ctx, a); err != nil || count != 0 {
		t.Fatalf("follower count after = %d, %v", count, err)
	}
}

func TestSetHubFollowerRefusesABlockedRow(t *testing.T) {
	h := newBlocksHarness(t)
	a, b := h.user("fol-a2"), h.user("fol-b2")
	h.block(a, b, "fol-b2")
	row, err := h.q.SetHubFollower(h.ctx, sqlc.SetHubFollowerParams{
		LocalHubUserDid: a, RemoteHubUserDid: b, FollowerSeq: 1,
		RemoteHandle: "fol-b2", RemoteTenantID: "tenant-b",
		RemoteCountryShardID: 101})
	if err != nil || row.UpdatedRows != 0 {
		t.Fatalf("blocked follow = %+v, %v", row, err)
	}
}

func TestSettleHubFollowChangesOnlyAMatchingPendingCopy(t *testing.T) {
	h := newBlocksHarness(t)
	a, b := h.user("fol-a3"), h.user("fol-b3")
	h.ensureCopy(a, b, "fol-b3")
	settle := func(seq int64, state string) int64 {
		n, err := h.q.SettleHubFollow(h.ctx, sqlc.SettleHubFollowParams{
			LocalHubUserDid: a, RemoteHubUserDid: b, FollowSeq: seq,
			FollowState: sqlc.VetchiumHubFollowState(state)})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := settle(1, "following"); n != 0 {
		t.Fatalf("settled a none copy: %d", n)
	}
	now := time.Now().UTC()
	h.setCopy(a, b, "pending", 1, &now)
	if n := settle(2, "following"); n != 0 {
		t.Fatalf("settled another seq: %d", n)
	}
	if n := settle(1, "following"); n != 1 {
		t.Fatalf("settled = %d", n)
	}
	if n := settle(1, "rejected"); n != 0 {
		t.Fatalf("settled a following copy: %d", n)
	}
	h.setCopy(a, b, "pending", 2, &now)
	if n := settle(2, "rejected"); n != 1 {
		t.Fatalf("rejected = %d", n)
	}
	copyRow, err := h.q.GetHubRelationshipCopy(h.ctx, sqlc.GetHubRelationshipCopyParams{
		LocalHubUserDid: a, RemoteHubUserDid: b})
	// Settling never sets blocked_by_remote: only the versioned event does.
	if err != nil || copyRow.FollowState != sqlc.VetchiumHubFollowStateRejected ||
		copyRow.BlockedByRemote || copyRow.FollowedAt.Valid {
		t.Fatalf("copy = %+v, %v", copyRow, err)
	}
}

func TestApplyHubRelationshipChangedStoresTheChosenState(t *testing.T) {
	h := newBlocksHarness(t)
	a, b, c := h.user("fol-a4"), h.user("fol-b4"), h.user("fol-c4")
	now := time.Now().UTC()
	h.ensureCopy(a, b, "fol-b4")
	h.setCopy(a, b, "following", 3, &now)
	apply := func(blocked bool, state sqlc.VetchiumHubFollowState, seq int64) sqlc.GetHubRelationshipCopyRow {
		if err := h.q.ApplyHubRelationshipChanged(h.ctx, sqlc.ApplyHubRelationshipChangedParams{
			LocalHubUserDid: a, RemoteHubUserDid: b, RemoteHandle: "fol-b4",
			RemoteTenantID: "tenant-b", Blocked: blocked,
			FollowState: state, FollowSeq: seq}); err != nil {
			t.Fatal(err)
		}
		row, err := h.q.GetHubRelationshipCopy(h.ctx, sqlc.GetHubRelationshipCopyParams{
			LocalHubUserDid: a, RemoteHubUserDid: b})
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	// Leaving pending or following clears followed_at (the table check).
	row := apply(true, sqlc.VetchiumHubFollowStateRejected, 4)
	if row.FollowState != sqlc.VetchiumHubFollowStateRejected || !row.BlockedByRemote ||
		row.FollowSeq != 4 || row.FollowedAt.Valid {
		t.Fatalf("block = %+v", row)
	}
	row = apply(false, sqlc.VetchiumHubFollowStateNone, 4)
	if row.FollowState != sqlc.VetchiumHubFollowStateNone || row.BlockedByRemote {
		t.Fatalf("unblock = %+v", row)
	}
	// An event for a user with no copy creates one.
	if err := h.q.ApplyHubRelationshipChanged(h.ctx, sqlc.ApplyHubRelationshipChangedParams{
		LocalHubUserDid: a, RemoteHubUserDid: c, RemoteHandle: "fol-c4",
		RemoteTenantID: "tenant-b", Blocked: true,
		FollowState: sqlc.VetchiumHubFollowStateNone}); err != nil {
		t.Fatal(err)
	}
	blockers, err := h.q.HubBlockedByAny(h.ctx, sqlc.HubBlockedByAnyParams{
		LocalHubUserDid: a, CandidateDids: []pgtype.UUID{b, c}})
	if err != nil || len(blockers) != 1 || blockers[0] != c {
		t.Fatalf("blocked by = %v, %v", blockers, err)
	}
}

func TestFollowingCountLogAndListKeyset(t *testing.T) {
	h := newBlocksHarness(t)
	a := h.user("fol-a5")
	base := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	for i, handle := range []string{"fol-x5", "fol-y5", "fol-z5", "fol-w5"} {
		o := h.user(handle)
		h.ensureCopy(a, o, handle)
		state, at := "following", base.Add(time.Duration(i)*time.Minute)
		if i == 3 {
			state = "none"
			h.setCopy(a, o, state, 1, nil)
			continue
		}
		if i == 1 {
			state = "pending"
		}
		h.setCopy(a, o, state, 1, &at)
	}
	count, err := h.q.CountHubFollowing(h.ctx, a)
	if err != nil || count != 3 {
		t.Fatalf("following count = %d, %v", count, err)
	}
	first, err := h.q.ListHubFollowing(h.ctx, sqlc.ListHubFollowingParams{
		LocalHubUserDid: a, PageLimit: 3})
	if err != nil || len(first) != 2+1 {
		t.Fatalf("first page = %d, %v", len(first), err)
	}
	if first[0].RemoteHandle != "fol-z5" || first[1].RemoteHandle != "fol-y5" ||
		first[1].FollowState != sqlc.VetchiumHubFollowStatePending || first[2].RemoteHandle != "fol-x5" {
		t.Fatalf("order = %+v", first)
	}
	rest, err := h.q.ListHubFollowing(h.ctx, sqlc.ListHubFollowingParams{
		LocalHubUserDid: a, PageLimit: 3,
		BeforeFollowedAt: first[1].FollowedAt, BeforeRemoteHubUserDid: first[1].RemoteHubUserDid})
	if err != nil || len(rest) != 1 || rest[0].RemoteHandle != "fol-x5" {
		t.Fatalf("rest = %+v, %v", rest, err)
	}
	since := time.Now().UTC().Add(-time.Hour)
	for i := 0; i < 2; i++ {
		if err := h.q.InsertHubFollowLog(h.ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	logged, err := h.q.CountHubFollowLogSince(h.ctx, sqlc.CountHubFollowLogSinceParams{
		HubUserDid: a, Since: pgtype.Timestamptz{Time: since, Valid: true}})
	if err != nil || logged != 2 {
		t.Fatalf("log count = %d, %v", logged, err)
	}
	logged, err = h.q.CountHubFollowLogSince(h.ctx, sqlc.CountHubFollowLogSinceParams{
		HubUserDid: a, Since: pgtype.Timestamptz{Time: time.Now().UTC().Add(time.Hour), Valid: true}})
	if err != nil || logged != 0 {
		t.Fatalf("future log count = %d, %v", logged, err)
	}
}

func TestListHubLatestLivePosts(t *testing.T) {
	h := newBlocksHarness(t)
	a := h.user("fol-a6")
	base := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	ids := []string{
		"0123456789abcdefghij0123456789abcdefgh01",
		"0123456789abcdefghij0123456789abcdefgh02",
		"0123456789abcdefghij0123456789abcdefgh03",
	}
	for i, id := range ids {
		state := "live"
		body := "words"
		if i == 1 {
			state = "removed"
			body = ""
		}
		if _, err := h.tx.Exec(h.ctx, `INSERT INTO vetchium.hub_posts
            (post_id, author_hub_user_did, kind, body, state, created_at, removed_at)
            VALUES ($1, $2, 'post', NULLIF($3::text, ''),
                $4::text::vetchium.hub_post_state, $5::timestamptz,
                CASE WHEN $4::text = 'removed' THEN $5::timestamptz END)`,
			id, a, body, state, base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := h.q.ListHubLatestLivePosts(h.ctx, sqlc.ListHubLatestLivePostsParams{
		AuthorHubUserDid: a, PageLimit: 20})
	if err != nil || len(rows) != 2 || rows[0].PostID != ids[2] || rows[1].PostID != ids[0] {
		t.Fatalf("latest = %+v, %v", rows, err)
	}
}

func TestHubUserDeleteCascadesRelationshipsCopiesAndLog(t *testing.T) {
	h := newBlocksHarness(t)
	a, b := h.user("fol-a7"), h.user("fol-b7")
	h.ensureRelationship(a, b, "fol-b7")
	h.ensureCopy(a, b, "fol-b7")
	if err := h.q.InsertHubFollowLog(h.ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := h.tx.Exec(h.ctx, `DELETE FROM vetchium.hub_users WHERE hub_user_did = $1`, a); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := h.tx.QueryRow(h.ctx, `SELECT
        (SELECT count(*) FROM vetchium.hub_relationships WHERE local_hub_user_did = $1) +
        (SELECT count(*) FROM vetchium.hub_relationship_copies WHERE local_hub_user_did = $1) +
        (SELECT count(*) FROM vetchium.hub_follow_log WHERE hub_user_did = $1)`, a).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("rows left after deleting the Hub user: %d", n)
	}
}

func TestRelationshipSelfRowsViolateChecks(t *testing.T) {
	h := newBlocksHarness(t)
	a := h.user("fol-a8")
	for _, statement := range []string{
		`INSERT INTO vetchium.hub_relationships
            (local_hub_user_did, remote_hub_user_did, remote_handle, remote_tenant_id)
            VALUES ($1, $1, 'self', 'tenant-a')`,
		`INSERT INTO vetchium.hub_relationship_copies
            (local_hub_user_did, remote_hub_user_did, remote_handle, remote_tenant_id)
            VALUES ($1, $1, 'self', 'tenant-a')`,
	} {
		sp, err := h.tx.Begin(h.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sp.Exec(h.ctx, statement, a); err == nil {
			t.Fatalf("self row succeeded: %s", statement)
		}
		_ = sp.Rollback(h.ctx)
	}
}
