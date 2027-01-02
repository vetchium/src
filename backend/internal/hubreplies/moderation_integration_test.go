package hubreplies

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	federationspec "github.com/vetchium/src/typespec/federation"
	hubposts "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/db/sqlc"
	"backend/internal/postread"
)

func (f *fixture) moderated(
	owner, author pgtype.UUID, post, reply string, version int64, hidden bool,
) federationspec.EventDeliveryOutcome {
	return f.deliver(federationspec.HubReplyModeratedKind, owner,
		federationspec.AggregateHubReply, reply, version,
		federationspec.HubReplyModeratedPayload{
			PostID: hubposts.PostID(post), ReplyID: hubposts.PostID(reply),
			Hidden: hidden, AuthorHubUserDID: didOf(author),
		})
}

// shown is what viewer gets of the top-level replies of post and of their
// sub-replies: state and words of each.
func (f *fixture) shown(owner, viewer pgtype.UUID, post string) string {
	f.t.Helper()
	replies, _, err := postread.Reader{Queries: sqlc.New(f.app)}.Thread(
		f.ctx, owner, post, nil, nil, viewer, false, nil, 20, 5)
	if err != nil {
		f.t.Fatal(err)
	}
	text := ""
	for _, top := range replies {
		for _, reply := range append(
			[]hubposts.Reply{top.Reply}, subReplies(top.SubReplies)...) {
			body := "-"
			if reply.Body != nil {
				body = *reply.Body
			}
			text += fmt.Sprintf("%s:%s;", reply.State, body)
		}
	}
	return text
}

func TestReplyModeratedHidesTheCopyAndAppliesTheCountRuleIntegration(t *testing.T) {
	f := newFixture(t)
	owner, replier, stranger := f.newUser(), f.newUser(), f.newUser()
	post, top, sub := f.thread(owner, replier)
	words := f.scalar(`SELECT body FROM vetchium.hub_post_replies
        WHERE post_id = $1 AND reply_id = $2`, post, top)
	before := f.shown(owner, stranger, post)

	if got := f.moderated(owner, replier, post, sub, 2, true); got != federationspec.EventApplied {
		t.Fatalf("hide = %s", got)
	}
	if got := f.counts(post) + " " + f.childCounts(post, top); got != "1 0/1" {
		t.Fatalf("counts after hide = %s", got)
	}
	f.moderated(owner, replier, post, top, 2, true)
	if got := f.counts(post); got != "0" {
		t.Fatalf("count after hiding both = %s", got)
	}
	// Only the author reads the words; the post owner does not
	// (MOD-PST-005). The hidden sub-reply leaves a placeholder above it.
	for _, viewer := range []pgtype.UUID{owner, stranger} {
		if got := f.shown(owner, viewer, post); got != "placeholder:-;" {
			t.Errorf("another viewer sees %q", got)
		}
	}
	if got := f.shown(owner, replier, post); got != before {
		t.Errorf("the author sees %q, want %q", got, before)
	}
	// The owner can neither hide nor unhide it, and nothing changes.
	if _, err := sqlc.New(f.owner).SetHubPostReplyState(f.ctx,
		sqlc.SetHubPostReplyStateParams{
			PostID: post, ReplyID: top,
			NewState: sqlc.VetchiumHubPostReplyStateHiddenByOwner,
		}); !isNoRows(err) {
		t.Errorf("owner hid a moderated reply: %v", err)
	}

	f.moderated(owner, replier, post, top, 3, false)
	f.moderated(owner, replier, post, sub, 3, false)
	if got := f.counts(post) + " " + f.childCounts(post, top); got != "2 1/1" {
		t.Fatalf("counts after restore = %s", got)
	}
	if got := f.copyState(post, top); got != "live:"+words+":1" {
		t.Fatalf("copy after restore = %s", got)
	}
	// A hide delayed past the restore changes nothing (MOD-PST-004).
	if got := f.moderated(owner, replier, post, top, 2, true); got != federationspec.EventSuperseded {
		t.Fatalf("late hide = %s", got)
	}
	// Another user's event changes nothing.
	f.moderated(owner, stranger, post, top, 9, true)
	if got := f.counts(post); got != "2" {
		t.Fatalf("count after a forged hide = %s", got)
	}
}

func TestReplyModeratedWithLaterAndEarlierEventsIntegration(t *testing.T) {
	f := newFixture(t)
	owner, replier := f.newUser(), f.newUser()
	post, top, sub := f.thread(owner, replier)

	hidden := func() string {
		return f.scalar(`SELECT hidden_by_moderation::text
            FROM vetchium.hub_post_replies
            WHERE post_id = $1 AND reply_id = $2`, post, top)
	}

	// An edit delayed past a hide still reaches the copy, which stays hidden.
	f.moderated(owner, replier, post, top, 3, true)
	if got := f.edited(owner, replier, post, top, 2, "late words", 2); got != federationspec.EventApplied {
		t.Fatalf("late edit = %s", got)
	}
	if got := f.copyState(post, top) + " " + hidden(); got != "live:late words:2 true" {
		t.Fatalf("copy after the late edit = %s", got)
	}
	// A restore delayed past a later edit still shows the copy.
	f.edited(owner, replier, post, top, 5, "newer words", 3)
	if got := f.moderated(owner, replier, post, top, 4, false); got != federationspec.EventApplied {
		t.Fatalf("late restore = %s", got)
	}
	if got := f.copyState(post, top) + " " + hidden(); got != "live:newer words:3 false" {
		t.Fatalf("copy after the late restore = %s", got)
	}
	// The removal of a hidden reply lowers no count a second time.
	f.moderated(owner, replier, post, top, 6, true)
	if got := f.counts(post); got != "1" {
		t.Fatalf("count after hide = %s", got)
	}
	f.removed(owner, replier, post, top, 8)
	if got := f.copyState(post, top) + " " + f.counts(post); got != "author_removed:-:3 1" {
		t.Fatalf("after removal = %s", got)
	}

	// A reply the owner hid is not counted, so moderation moves no count.
	f.exec(`UPDATE vetchium.hub_post_replies SET state = 'hidden_by_owner'
        WHERE post_id = $1 AND reply_id = $2`, post, sub)
	f.moderated(owner, replier, post, sub, 2, true)
	if got := f.counts(post); got != "1" {
		t.Fatalf("count after hiding an owner-hidden reply = %s", got)
	}
	if got := f.shown(owner, owner, post); got != "placeholder:-;" {
		t.Errorf("the owner sees %q", got)
	}
	f.moderated(owner, replier, post, sub, 3, false)
	if got := f.counts(post); got != "1" {
		t.Fatalf("count after restoring an owner-hidden reply = %s", got)
	}
}

func subReplies(replies []hubposts.MeshReply) []hubposts.Reply {
	plain := make([]hubposts.Reply, len(replies))
	for index, reply := range replies {
		plain[index] = reply.Reply
	}
	return plain
}
