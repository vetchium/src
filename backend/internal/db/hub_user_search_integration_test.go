package db

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	hubspec "github.com/vetchium/src/typespec/hub"
	followsspec "github.com/vetchium/src/typespec/hub/follows"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/usersearch"
)

// searchUser inserts a Hub user and returns its DID. The handle carries the
// sequence so tests can name the users they expect.
func (h *blocksHarness) searchUser(
	seq int, display, alias, state string,
) (pgtype.UUID, string) {
	h.t.Helper()
	did, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		h.t.Fatal(err)
	}
	handle := fmt.Sprintf("srch%04d-%011d", seq, seq)
	var aliasValue any
	if alias != "" {
		aliasValue = alias
	}
	if _, err := h.tx.Exec(h.ctx, `INSERT INTO vetchium.hub_users
        (hub_user_did, handle, email_address, email_digest, display_name,
         profile_alias, hub_user_state, password_hash, resident_country,
         hub_plan_oid)
        VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), $4, $5,
                $6::vetchium.hub_user_state, 'test-hash', 'SG',
                'hub-free-tier')`,
		did, handle, fmt.Sprintf("search-%d-%s@example.com", seq,
			dbvalue.FormatUUID(did)), display, aliasValue, state,
	); err != nil {
		h.t.Fatal(err)
	}
	return did, handle
}

func (h *blocksHarness) search(
	query string, viewer pgtype.UUID, limit int32, after *sqlc.SearchHubUsersRow,
) []sqlc.SearchHubUsersRow {
	h.t.Helper()
	contains, prefix := usersearch.Patterns(query)
	params := sqlc.SearchHubUsersParams{
		ContainsPattern: contains, PrefixPattern: prefix,
		ViewerHubUserDid: viewer, PageLimit: limit,
	}
	if after != nil {
		params.AfterPrefixRank = pgtype.Int4{Int32: after.PrefixRank, Valid: true}
		params.AfterSortName = pgtype.Text{String: after.SortName, Valid: true}
		params.AfterHandle = pgtype.Text{String: after.Handle, Valid: true}
	}
	rows, err := h.q.SearchHubUsers(h.ctx, params)
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func handles(rows []sqlc.SearchHubUsersRow) []string {
	result := make([]string, len(rows))
	for index, row := range rows {
		result[index] = row.Handle
	}
	return result
}

func TestSearchHubUsersMatchesNameHandleAndAliasIgnoringCase(t *testing.T) {
	h := newBlocksHarness(t)
	viewer, _ := h.searchUser(1, "Viewer Zqxa", "", "active")
	_, byName := h.searchUser(2, "Anna ZQXA Smith", "", "active")
	_, byAlias := h.searchUser(3, "Someone Else", "zqxa-alias", "active")
	_, byHandle := h.searchUser(4, "Handle Match", "", "active")
	_, accent := h.searchUser(5, "ÉMILE Zqxa", "", "active")
	h.searchUser(6, "Unrelated", "", "active")

	rows := h.search("zqxa", viewer, 20, nil)
	got := handles(rows)
	for _, want := range []string{byName, byAlias, accent} {
		if !slices.Contains(got, want) {
			t.Errorf("zqxa: missing %s in %v", want, got)
		}
	}
	if slices.Contains(got, byHandle) {
		t.Errorf("zqxa: matched an unrelated user: %v", got)
	}
	if got := handles(h.search("srch0004-0", viewer, 20, nil)); !slices.Equal(got, []string{byHandle}) {
		t.Errorf("handle substring: %v", got)
	}
	if got := handles(h.search("ÉMILE", viewer, 20, nil)); !slices.Equal(got, []string{accent}) {
		t.Errorf("upper-case non-ASCII: %v", got)
	}
	if got := handles(h.search("émile", viewer, 20, nil)); !slices.Equal(got, []string{accent}) {
		t.Errorf("lower-case non-ASCII: %v", got)
	}
}

func TestSearchHubUsersLeavesOutTheViewerAndInactiveUsers(t *testing.T) {
	h := newBlocksHarness(t)
	viewer, viewerHandle := h.searchUser(11, "Zqxb Viewer", "", "active")
	_, other := h.searchUser(12, "Zqxb Other", "", "active")
	h.searchUser(13, "Zqxb Provisioning", "", "provisioning")
	h.searchUser(14, "Zqxb Disabled", "", "disabled")
	got := handles(h.search("zqxb", viewer, 20, nil))
	if !slices.Equal(got, []string{other}) || slices.Contains(got, viewerHandle) {
		t.Fatalf("got %v", got)
	}
}

func TestSearchHubUsersTakesWildcardsLiterally(t *testing.T) {
	h := newBlocksHarness(t)
	viewer, _ := h.searchUser(21, "Viewer", "", "active")
	_, percent := h.searchUser(22, "Zq50% off", "", "active")
	_, underscore := h.searchUser(23, "Zq_under", "", "active")
	_, slash := h.searchUser(24, `Zq\slash`, "", "active")
	h.searchUser(25, "Zq50 off", "", "active")
	h.searchUser(26, "Zqxunder", "", "active")
	h.searchUser(27, "Zqslash", "", "active")
	for query, want := range map[string]string{
		"zq50%": percent,
		"zq_u":  underscore,
		`zq\sl`: slash,
	} {
		if got := handles(h.search(query, viewer, 20, nil)); !slices.Equal(got, []string{want}) {
			t.Errorf("%q: %v, want [%s]", query, got, want)
		}
	}
	if got := h.search("%", viewer, 20, nil); len(got) != 1 {
		t.Errorf("a lone %%: %v", handles(got))
	}
}

func TestSearchHubUsersListsPrefixMatchesFirst(t *testing.T) {
	h := newBlocksHarness(t)
	viewer, _ := h.searchUser(31, "Viewer", "", "active")
	_, contains := h.searchUser(32, "Aaa zqc", "", "active")
	_, prefix := h.searchUser(33, "Zqc Bbb", "", "active")
	_, aliasPrefix := h.searchUser(34, "Ccc", "zqc-alias", "active")
	rows := h.search("zqc", viewer, 20, nil)
	if got, want := handles(rows), []string{aliasPrefix, prefix, contains}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if rows[0].PrefixRank != 0 || rows[1].PrefixRank != 0 || rows[2].PrefixRank != 1 {
		t.Errorf("ranks %d %d %d", rows[0].PrefixRank, rows[1].PrefixRank, rows[2].PrefixRank)
	}
}

func TestSearchHubUsersKeysetPagesAreCompleteWithTies(t *testing.T) {
	h := newBlocksHarness(t)
	viewer, _ := h.searchUser(41, "Viewer", "", "active")
	var want []string
	for seq := 42; seq < 49; seq++ {
		// Every user shares one display name, so only the handle breaks ties.
		_, handle := h.searchUser(seq, "Zqd Same", "", "active")
		want = append(want, handle)
	}
	_, other := h.searchUser(49, "Aaa zqd", "", "active")
	want = append(want, other)

	var got []string
	var after *sqlc.SearchHubUsersRow
	for page := 0; page < 10; page++ {
		rows := h.search("zqd", viewer, 4, after)
		more := len(rows) > 3
		if more {
			rows = rows[:3]
		}
		got = append(got, handles(rows)...)
		if !more {
			break
		}
		after = &rows[len(rows)-1]
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if rows := h.search("zqd", viewer, 100, nil); len(rows) != len(want) {
		t.Fatalf("one page has %d users", len(rows))
	}
	if rows := h.search("zqd", viewer, 9, nil); len(rows) != 8 {
		t.Fatalf("limit above the matches returned %d", len(rows))
	}
	if rows := h.search("zqd", viewer, 8, nil); len(rows) != 8 {
		t.Fatalf("limit at the matches returned %d", len(rows))
	}
}

func TestSearchUsersReportsHasMore(t *testing.T) {
	h := newBlocksHarness(t)
	viewer, _ := h.searchUser(51, "Viewer", "", "active")
	for seq := 52; seq < 55; seq++ {
		h.searchUser(seq, fmt.Sprintf("Zqe %d", seq), "", "active")
	}
	searcher := usersearch.Searcher{Queries: h.q}
	for limit, more := range map[int32]bool{2: true, 3: false, 4: false} {
		response, err := searcher.Search(h.ctx, searchRequest(viewer, "zqe", limit))
		if err != nil || response.HasMore != more {
			t.Fatalf("limit %d: %+v, %v", limit, response, err)
		}
		if int32(len(response.Users)) > limit {
			t.Fatalf("limit %d returned %d users", limit, len(response.Users))
		}
	}
}

func TestRelationshipStatesAreReadInOneStatement(t *testing.T) {
	h := newBlocksHarness(t)
	viewer, _ := h.searchUser(61, "Viewer", "", "active")
	following, followingHandle := h.searchUser(62, "Following", "", "active")
	blocked, blockedHandle := h.searchUser(63, "Blocked", "", "active")
	muted, mutedHandle := h.searchUser(64, "Muted", "", "active")
	blocker, blockerHandle := h.searchUser(65, "Blocker", "", "active")
	stranger, _ := h.searchUser(66, "Stranger", "", "active")
	h.ensureCopy(viewer, following, followingHandle)
	at := time.Now().UTC()
	h.setCopy(viewer, following, "following", 1, &at)
	h.ensureCopy(viewer, blocker, blockerHandle)
	if _, err := h.tx.Exec(h.ctx, `UPDATE vetchium.hub_relationship_copies
        SET blocked_by_remote = true
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		viewer, blocker); err != nil {
		t.Fatal(err)
	}
	h.block(viewer, blocked, blockedHandle)
	if _, err := h.tx.Exec(h.ctx, `INSERT INTO vetchium.hub_user_mutes
        (muter_hub_user_did, muted_hub_user_did, muted_handle,
         muted_country_shard_id)
        VALUES ($1, $2, $3, 101)`, viewer, muted, mutedHandle); err != nil {
		t.Fatal(err)
	}
	rows, err := h.q.GetHubRelationshipStatesByDIDs(h.ctx,
		sqlc.GetHubRelationshipStatesByDIDsParams{
			ViewerHubUserDid: viewer,
			CandidateDids:    []pgtype.UUID{following, blocked, muted, blocker, stranger},
		})
	if err != nil || len(rows) != 5 {
		t.Fatalf("rows = %d, %v", len(rows), err)
	}
	byDID := map[pgtype.UUID]sqlc.GetHubRelationshipStatesByDIDsRow{}
	for _, row := range rows {
		byDID[row.RemoteHubUserDid] = row
	}
	if r := byDID[following]; r.FollowState != sqlc.VetchiumHubFollowStateFollowing || r.Blocked || r.Muted || r.BlockedByThem {
		t.Errorf("following = %+v", r)
	}
	if r := byDID[blocked]; !r.Blocked || r.Muted || r.BlockedByThem || r.FollowState != sqlc.VetchiumHubFollowStateNone {
		t.Errorf("blocked = %+v", r)
	}
	if r := byDID[muted]; !r.Muted || r.Blocked {
		t.Errorf("muted = %+v", r)
	}
	if r := byDID[blocker]; !r.BlockedByThem || r.Blocked {
		t.Errorf("blocker = %+v", r)
	}
	if r := byDID[stranger]; r.Blocked || r.Muted || r.BlockedByThem || r.FollowState != sqlc.VetchiumHubFollowStateNone {
		t.Errorf("stranger = %+v", r)
	}
}

func searchRequest(
	viewer pgtype.UUID, query string, limit int32,
) followsspec.PeerSearchUsersRequest {
	return followsspec.PeerSearchUsersRequest{
		ViewerHubUserDID: hubspec.HubUserDID(dbvalue.FormatUUID(viewer)),
		Query:            query, Limit: limit,
	}
}
