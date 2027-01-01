package posts

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/db/sqlc"
	hubruntime "backend/internal/hub"
)

func stored(t *testing.T, details problem.Details) []byte {
	t.Helper()
	body, err := json.Marshal(details)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestRejectionKeepsDeclaredProblems(t *testing.T) {
	t.Parallel()
	for _, want := range []problem.Details{
		hubproblem.HubPostNotFoundError, hubproblem.HubPostRepliesClosedError,
		hubproblem.HubPostReplyRefusedError, hubproblem.HubReplyNotFoundError,
		hubproblem.HubPostLimitReachedError,
	} {
		got := rejection(stored(t, want))
		if got.(problem.Details).Type != want.Type {
			t.Errorf("rejection(%s) = %v", want.Type, got)
		}
	}
	invalid := problem.ValidationFailedError
	invalid.Fields = []string{"parent_reply_id"}
	got := rejection(stored(t, invalid)).(problem.Details)
	if got.Type != problem.ValidationFailedError.Type ||
		len(got.Fields) != 1 || got.Fields[0] != "parent_reply_id" {
		t.Errorf("validation problem = %+v", got)
	}
}

func TestRejectionHidesUndeclaredProblems(t *testing.T) {
	t.Parallel()
	for name, body := range map[string][]byte{
		"initiator mismatch": stored(t, problem.InternalServerError),
		"not a problem":      []byte("{"),
	} {
		got := rejection(body).(problem.Details)
		if got.Type != hubproblem.HubPostUnavailableError.Type {
			t.Errorf("%s: rejection = %+v", name, got)
		}
	}
}

func TestEditReplyProblemOrder(t *testing.T) {
	t.Parallel()
	live := sqlc.GetHubReplyTextRow{
		State: sqlc.VetchiumHubReplyTextStateLive, WindowOpen: true, Revision: 2,
	}
	removed := live
	removed.State = sqlc.VetchiumHubReplyTextStateRemoved
	closed := live
	closed.WindowOpen = false
	for name, tc := range map[string]struct {
		row      sqlc.GetHubReplyTextRow
		revision int32
		want     problem.Details
	}{
		"not live wins":     {removed, 1, hubproblem.HubReplyNotFoundError},
		"window before rev": {closed, 1, hubproblem.HubPostEditClosedError},
		"stale revision":    {live, 1, hubproblem.HubPostConflictError},
		"concurrent edit":   {live, 2, hubproblem.HubPostConflictError},
	} {
		got := editReplyProblem(tc.row, tc.revision).(problem.Details)
		if got.Type != tc.want.Type {
			t.Errorf("%s: %s, want %s", name, got.Type, tc.want.Type)
		}
	}
}

func TestCountDeltas(t *testing.T) {
	t.Parallel()
	live := sqlc.VetchiumHubPostReplyStateLive
	hidden := sqlc.VetchiumHubPostReplyStateHiddenByOwner
	for name, tc := range map[string]struct {
		from, to     sqlc.VetchiumHubPostReplyState
		sub          bool
		reply, child int32
	}{
		"hide top-level":   {live, hidden, false, -1, 0},
		"hide sub-reply":   {live, hidden, true, -1, -1},
		"unhide sub-reply": {hidden, live, true, 1, 1},
		"repeat":           {hidden, hidden, true, 0, 0},
	} {
		reply, child := countDeltas(tc.from, tc.to, tc.sub)
		if reply != tc.reply || child != tc.child {
			t.Errorf("%s: (%d, %d), want (%d, %d)",
				name, reply, child, tc.reply, tc.child)
		}
	}
}

func meshReply(did string, handle string) postsspec.MeshReply {
	return postsspec.MeshReply{
		Reply:            postsspec.Reply{AuthorHandle: hubspec.HubHandle(handle)},
		AuthorHubUserDID: hubspec.HubUserDID(did),
	}
}

func TestDropMutedKeepsOrderAndStripsDID(t *testing.T) {
	t.Parallel()
	replies := []postsspec.MeshReply{
		meshReply("a", "alice"), meshReply("b", "bob"), meshReply("a", "alice"),
		meshReply("c", "carol"),
	}
	kept := dropMuted(replies, map[hubspec.HubUserDID]bool{"b": true}, nil)
	if len(kept) != 3 || kept[0].AuthorHandle != "alice" ||
		kept[1].AuthorHandle != "alice" || kept[2].AuthorHandle != "carol" {
		t.Fatalf("kept = %+v", kept)
	}
	if len(dropMuted(nil, nil, nil)) != 0 {
		t.Fatal("empty page must stay empty")
	}
}

func TestParentRefusal(t *testing.T) {
	t.Parallel()
	const owner, replier, other = hubspec.HubUserDID("o"), hubspec.HubUserDID("r"),
		hubspec.HubUserDID("x")
	parent := func(author hubspec.HubUserDID, state postsspec.ThreadReplyState,
		grandparent *postsspec.PostID,
	) postsspec.MeshGetReplyResponse {
		return postsspec.MeshGetReplyResponse{
			AuthorHubUserDID: author, AuthorCountryShardID: 102, State: state,
			ParentReplyID: grandparent,
		}
	}
	never := func(hubspec.HubUserDID, directoryspec.CountryShardID) (bool, error) {
		t.Error("a block check ran for the owner or the replier")
		return false, nil
	}
	grandparent := postsspec.PostID("g")
	for name, tc := range map[string]struct {
		parent  postsspec.MeshGetReplyResponse
		blocked func(hubspec.HubUserDID, directoryspec.CountryShardID) (bool, error)
		want    *problem.Details
	}{
		"owner's reply skips check": {parent(owner, postsspec.ThreadReplyLive, nil), never, nil},
		"own reply skips check":     {parent(replier, postsspec.ThreadReplyLive, nil), never, nil},
		"hidden parent":             {parent(other, postsspec.ThreadReplyHidden, nil), never, &hubproblem.HubReplyNotFoundError},
		"placeholder parent":        {parent(other, postsspec.ThreadReplyPlaceholder, nil), never, &hubproblem.HubReplyNotFoundError},
		"reply to a sub-reply": {
			parent(other, postsspec.ThreadReplyLive, &grandparent), never,
			&problem.ValidationFailedError,
		},
		"blocked": {
			parent(other, postsspec.ThreadReplyLive, nil),
			func(hubspec.HubUserDID, directoryspec.CountryShardID) (bool, error) { return true, nil },
			&hubproblem.HubPostReplyRefusedError,
		},
		"not blocked": {
			parent(other, postsspec.ThreadReplyLive, nil),
			func(hubspec.HubUserDID, directoryspec.CountryShardID) (bool, error) { return false, nil },
			nil,
		},
		"region down fails closed": {
			parent(other, postsspec.ThreadReplyLive, nil),
			func(hubspec.HubUserDID, directoryspec.CountryShardID) (bool, error) {
				return false, errors.New("unavailable")
			},
			&hubproblem.HubPostUnavailableError,
		},
	} {
		got, err := parentRefusal(tc.parent, owner, replier, tc.blocked)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		switch {
		case tc.want == nil && got != nil:
			t.Errorf("%s: refused with %v", name, got)
		case tc.want != nil && (got == nil || got.(problem.Details).Type != tc.want.Type):
			t.Errorf("%s: got %v, want %s", name, got, tc.want.Type)
		}
	}
}

func TestAnswerRefusal(t *testing.T) {
	t.Parallel()
	const owner, replier, other = hubspec.HubUserDID("o"), hubspec.HubUserDID("r"),
		hubspec.HubUserDID("x")
	parent, elsewhere := postsspec.PostID("p"), postsspec.PostID("q")
	target := func(author hubspec.HubUserDID, state postsspec.ThreadReplyState,
		under *postsspec.PostID,
	) postsspec.MeshGetReplyResponse {
		return postsspec.MeshGetReplyResponse{
			AuthorHubUserDID: author, AuthorCountryShardID: 102, State: state,
			ParentReplyID: under,
		}
	}
	never := func(hubspec.HubUserDID, directoryspec.CountryShardID) (bool, error) {
		t.Error("a block check ran for the owner or the replier")
		return false, nil
	}
	answer := func(blocked bool, err error) func(
		hubspec.HubUserDID, directoryspec.CountryShardID) (bool, error) {
		return func(hubspec.HubUserDID, directoryspec.CountryShardID) (bool, error) {
			return blocked, err
		}
	}
	for name, tc := range map[string]struct {
		target  postsspec.MeshGetReplyResponse
		blocked func(hubspec.HubUserDID, directoryspec.CountryShardID) (bool, error)
		want    *problem.Details
	}{
		"owner's sub-reply skips check": {target(owner, postsspec.ThreadReplyLive, &parent), never, nil},
		"own sub-reply skips check":     {target(replier, postsspec.ThreadReplyLive, &parent), never, nil},
		"a top-level reply":             {target(other, postsspec.ThreadReplyLive, nil), never, &hubproblem.HubReplyNotFoundError},
		"a sub-reply of another parent": {target(other, postsspec.ThreadReplyLive, &elsewhere), never, &hubproblem.HubReplyNotFoundError},
		"hidden target":                 {target(other, postsspec.ThreadReplyHidden, &parent), never, &hubproblem.HubReplyNotFoundError},
		"placeholder target":            {target(other, postsspec.ThreadReplyPlaceholder, &parent), never, &hubproblem.HubReplyNotFoundError},
		"blocked":                       {target(other, postsspec.ThreadReplyLive, &parent), answer(true, nil), &hubproblem.HubPostReplyRefusedError},
		"not blocked":                   {target(other, postsspec.ThreadReplyLive, &parent), answer(false, nil), nil},
		"region down fails closed": {
			target(other, postsspec.ThreadReplyLive, &parent),
			answer(false, errors.New("unavailable")),
			&hubproblem.HubPostUnavailableError,
		},
	} {
		got, err := answerRefusal(parent)(tc.target, owner, replier, tc.blocked)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		switch {
		case tc.want == nil && got != nil:
			t.Errorf("%s: refused with %v", name, got)
		case tc.want != nil && (got == nil || got.(problem.Details).Type != tc.want.Type):
			t.Errorf("%s: got %v, want %s", name, got, tc.want.Type)
		}
	}
}

func TestDropMutedFiltersSubRepliesToo(t *testing.T) {
	t.Parallel()
	top := meshReply("a", "alice")
	top.SubReplies = []postsspec.MeshReply{
		meshReply("b", "bob"), meshReply("c", "carol"),
	}
	only := meshReply("a", "alice")
	only.SubReplies = []postsspec.MeshReply{meshReply("b", "bob")}
	kept := dropMuted(
		[]postsspec.MeshReply{top, only},
		map[hubspec.HubUserDID]bool{"b": true},
		map[hubspec.HubUserDID]bool{"c": true})
	if len(kept) != 2 || len(kept[0].SubReplies) != 1 ||
		kept[0].SubReplies[0].AuthorHandle != "carol" ||
		!kept[0].SubReplies[0].BlockedByAuthor {
		t.Fatalf("kept = %+v", kept)
	}
	if kept[1].SubReplies != nil {
		t.Fatalf("a muted sub-reply left an empty list: %+v", kept[1])
	}
	if got := withSubReplies([]postsspec.MeshReply{top, only}); len(got) != 5 {
		t.Fatalf("both levels = %d, want 5", len(got))
	}
}

func TestReplyKeysBindThreadAndTab(t *testing.T) {
	t.Parallel()
	s := &hubruntime.Server{CredentialKey: [32]byte{1}}
	owner := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	parent := postsspec.PostID("p")
	top := threadScope(owner, "post", nil, false)
	sub := threadScope(owner, "post", &parent, false)
	signed, err := signKey(s, repliesPurpose, top, "inner")
	if err != nil {
		t.Fatal(err)
	}
	if inner, ok := verifyKey(s, repliesPurpose, top, signed); !ok || inner != "inner" {
		t.Fatalf("verify = %q, %v", inner, ok)
	}
	if _, ok := verifyKey(s, repliesPurpose, sub, signed); ok {
		t.Fatal("a top-level key paged the sub-replies")
	}
	if _, ok := verifyKey(s, repliesPurpose, threadScope(owner, "other", nil, false), signed); ok {
		t.Fatal("a key paged another post")
	}
	if _, ok := verifyKey(s, authorRepliesPurpose, top, signed); ok {
		t.Fatal("a thread key paged the Replies tab")
	}
	if _, ok := verifyListKey(s, owner, nil, signed); ok {
		t.Fatal("a thread key paged the posts list")
	}
}

func TestDropMutedMarksTheAuthorsWhoBlockedTheViewer(t *testing.T) {
	t.Parallel()
	replies := []postsspec.MeshReply{
		meshReply("a", "alice"), meshReply("b", "bob"), meshReply("c", "carol"),
	}
	kept := dropMuted(replies, map[hubspec.HubUserDID]bool{"b": true},
		map[hubspec.HubUserDID]bool{"a": true, "b": true})
	if len(kept) != 2 || !kept[0].BlockedByAuthor || kept[1].BlockedByAuthor {
		t.Fatalf("kept = %+v", kept)
	}
}

type blockedByStub struct {
	asked   []pgtype.UUID
	blocked map[pgtype.UUID]bool
}

func (b *blockedByStub) HubBlockedByAny(
	_ context.Context, arg sqlc.HubBlockedByAnyParams,
) ([]pgtype.UUID, error) {
	b.asked = arg.CandidateDids
	found := []pgtype.UUID{}
	for _, did := range arg.CandidateDids {
		if b.blocked[did] {
			found = append(found, did)
		}
	}
	return found, nil
}

func TestEditRefusedWhenThePostOwnerOrTheParentAuthorBlockedTheEditor(t *testing.T) {
	t.Parallel()
	editor := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	owner := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	parent := pgtype.UUID{Bytes: [16]byte{3}, Valid: true}
	top := sqlc.GetHubReplyTextRow{PostOwnerHubUserDid: owner}
	sub := sqlc.GetHubReplyTextRow{
		PostOwnerHubUserDid: owner, ParentAuthorHubUserDid: parent,
	}
	target := pgtype.UUID{Bytes: [16]byte{4}, Valid: true}
	answer := sqlc.GetHubReplyTextRow{
		PostOwnerHubUserDid: owner, ParentAuthorHubUserDid: parent,
		ReplyToAuthorHubUserDid: target,
	}
	for name, tc := range map[string]struct {
		row     sqlc.GetHubReplyTextRow
		blocked map[pgtype.UUID]bool
		asked   int
		want    bool
	}{
		"nobody blocked":           {top, nil, 1, false},
		"the owner blocked":        {top, map[pgtype.UUID]bool{owner: true}, 1, true},
		"the parent author":        {sub, map[pgtype.UUID]bool{parent: true}, 2, true},
		"the owner of a sub-reply": {sub, map[pgtype.UUID]bool{owner: true}, 2, true},
		"a stranger blocked":       {sub, map[pgtype.UUID]bool{editor: true}, 2, false},
		"the answered author":      {answer, map[pgtype.UUID]bool{target: true}, 3, true},
		"nobody, with an answer":   {answer, nil, 3, false},
	} {
		stub := &blockedByStub{blocked: tc.blocked}
		got, err := editRefused(context.Background(), stub, editor, tc.row)
		if err != nil || got != tc.want || len(stub.asked) != tc.asked {
			t.Errorf("%s: refused=%v asked=%d err=%v", name, got, len(stub.asked), err)
		}
	}
}

func TestOnceForEachAuthorAsksOncePerAuthor(t *testing.T) {
	t.Parallel()
	calls := map[hubspec.HubUserDID]int{}
	ask := onceForEachAuthor(func(
		author hubspec.HubUserDID, _ directoryspec.CountryShardID,
	) (bool, error) {
		calls[author]++
		return author == "blocker", nil
	})
	for _, author := range []hubspec.HubUserDID{"blocker", "blocker", "other"} {
		blocked, err := ask(author, 101)
		if err != nil || blocked != (author == "blocker") {
			t.Fatalf("ask(%s) = %v, %v", author, blocked, err)
		}
	}
	if calls["blocker"] != 1 || calls["other"] != 1 {
		t.Fatalf("calls = %v, want one for each author", calls)
	}
}

func TestOnceForEachAuthorKeepsAFailure(t *testing.T) {
	t.Parallel()
	calls := 0
	failure := errors.New("mesh down")
	ask := onceForEachAuthor(func(
		hubspec.HubUserDID, directoryspec.CountryShardID,
	) (bool, error) {
		calls++
		return false, failure
	})
	for range 2 {
		if _, err := ask("author", 101); !errors.Is(err, failure) {
			t.Fatalf("err = %v, want the failure", err)
		}
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}
