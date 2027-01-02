package moderation_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"
)

// caseState is the case's status, state, version, and open reports.
func (h *harness) caseState(id moderationspec.ModerationCaseID) string {
	h.t.Helper()
	return h.text(`SELECT status || ' ' || state || ' ' || version || ' ' ||
            open_reports FROM vetchium.moderation_cases WHERE case_id = $1`, id)
}

func (h *harness) postState(id string) string {
	h.t.Helper()
	return h.text(`SELECT state::text || ' ' || COALESCE(body, '-')
        FROM vetchium.hub_posts WHERE post_id = $1`, id)
}

func (h *harness) replyState(id string) string {
	h.t.Helper()
	return h.text(`SELECT state::text || ' ' || COALESCE(body, '-') || ' ' || version
        FROM vetchium.hub_reply_texts WHERE reply_id = $1`, id)
}

// events are the events an owner's targets sent about aggregate, in order.
func (h *harness) events(aggregate string) string {
	h.t.Helper()
	return h.text(`SELECT COALESCE(string_agg(kind || ' ' || aggregate_version ||
            COALESCE(' ' || (convert_from(payload_bytes, 'UTF8')::jsonb
                ->> 'hidden'), ''), ', ' ORDER BY aggregate_version), '')
        FROM vetchium.federation_outbox WHERE aggregate_id = $1`, aggregate)
}

// decide makes one decision, which must answer 204.
func (h *harness) decide(
	token, operation string, id moderationspec.ModerationCaseID,
	version int32, extra object,
) {
	h.t.Helper()
	body := decision(operation, id, version, extra)
	if status, data := h.post(token, operation, body); status != http.StatusNoContent {
		h.t.Fatalf("%s %v = %d %s", operation, body, status, data)
	}
}

func decision(
	operation string, id moderationspec.ModerationCaseID, version int32,
	extra object,
) object {
	body := object{"case_id": id, "version": version}
	if operation == "hide-content" || operation == "delete-content" {
		body["reason_code"] = "V101"
	}
	for key, value := range extra {
		body[key] = value
	}
	return body
}

func TestDecideContentIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	author := s.HubUser()
	handle := h.handle(author)
	post := s.Post(author, "post", "live")
	article, slug, imageID := h.article(author)
	s.Exec(`INSERT INTO vetchium.hub_article_image_refs (article_id, object_id)
        VALUES ($1, $2::uuid)`, article, imageID)
	unpublished, _, _ := h.article(author)
	s.Exec(`UPDATE vetchium.hub_articles SET state = 'unpublished'
        WHERE article_id = $1`, unpublished)
	s.Exec(`UPDATE vetchium.hub_posts SET state = 'unpublished'
        WHERE post_id = $1`, unpublished)
	reply := s.Reply(author, post, "live")
	other := s.HubUser()
	target := s.Post(other, "post", "live")
	quote := s.Post(author, "post", "live")
	s.Exec(`UPDATE vetchium.hub_posts SET kind = 'quote',
            quote_target_type = 'timeline_post',
            quote_owner_principal_type = 'hub_user', quote_owner_did = $2,
            quote_owner_address = $3, quote_owner_country_shard_id = 104,
            quote_target_id = $4
        WHERE post_id = $1`, quote, other, h.handle(other), target)
	t.Cleanup(func() {
		_, _ = h.owner.Exec(context.Background(),
			`DELETE FROM vetchium.federation_outbox
             WHERE aggregate_id = ANY($1)`, []string{reply, quote})
	})
	both := h.admin(view, moderate, remove)

	posts := func(reference string) moderationspec.ModerationCase {
		return h.open(both, reference)
	}
	cases := []struct {
		name      string
		reference string
		id        string
		state     func(string) string
		hidden    string
		restored  string
		deleted   string
		events    string
	}{
		{"post", hubURL("u", handle, "posts", post), post, h.postState,
			"hidden Reported words", "live Reported words", "taken_down -", ""},
		{"quote", hubURL("u", handle, "posts", quote), quote, h.postState,
			"hidden Reported words", "live Reported words", "taken_down -",
			"hub-post-unquoted 2"},
		{"article", hubURL("u", handle, "articles", slug), article, h.postState,
			"hidden -", "live -", "taken_down -", ""},
		{"unpublished article", hubURL("u", handle, "posts", unpublished),
			unpublished, h.postState,
			"hidden -", "unpublished -", "taken_down -", ""},
		{"reply", hubURL("u", handle, "posts", post, "replies", reply), reply,
			h.replyState, "hidden A reply 2", "live A reply 3", "taken_down - 5",
			"hub-reply-moderated 2 true, hub-reply-moderated 3 false, " +
				"hub-reply-moderated 4 true, hub-reply-removed 5"},
	}
	// The reply of the deleted post would be marked by post removal, so the
	// reply runs first.
	cases[0], cases[4] = cases[4], cases[0]
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			h := &harness{t: t, owner: h.owner, app: h.app, seeded: s, handler: h.handler}
			opened := posts(test.reference)
			id := opened.CaseID
			stale := decision("hide-content", id, 2, nil)
			h.refused(both, "hide-content", stale, http.StatusConflict,
				"moderation-case-version-conflict")
			// Nothing else runs on visible content (MOD-DEC-004).
			for _, operation := range []string{
				"restore-content", "delete-content", "dismiss-moderation-reports",
			} {
				h.refused(both, operation, decision(operation, id, 1, nil),
					http.StatusConflict, "moderation-state-conflict")
			}
			h.decide(both, "hide-content", id, 1,
				object{"author_text": "Why", "notify": true})
			if got := test.state(test.id); got != test.hidden {
				t.Fatalf("after hide: %s", got)
			}
			if got := h.caseState(id); got != "hidden closed 2 0" {
				t.Fatalf("case after hide: %s", got)
			}
			h.refused(both, "hide-content", decision("hide-content", id, 2, nil),
				http.StatusConflict, "moderation-state-conflict")
			found := h.get(both, id)
			if fmt.Sprint(found.AllowedActions) != "[restore delete]" {
				t.Errorf("allowed actions of hidden: %v", found.AllowedActions)
			}
			h.decide(both, "restore-content", id, 2, nil)
			if got := test.state(test.id); got != test.restored {
				t.Fatalf("after restore: %s", got)
			}
			if got := h.caseState(id); got != "visible closed 3 0" {
				t.Fatalf("case after restore: %s", got)
			}
			h.decide(both, "hide-content", id, 3, nil)
			h.decide(both, "delete-content", id, 4, nil)
			if got := test.state(test.id); got != test.deleted {
				t.Fatalf("after delete: %s", got)
			}
			if got := h.caseState(id); got != "deleted closed 5 0" {
				t.Fatalf("case after delete: %s", got)
			}
			h.refused(both, "restore-content",
				decision("restore-content", id, 5, nil),
				http.StatusConflict, "moderation-state-conflict")
			if test.events != "" {
				if got := h.events(test.id); got != test.events {
					t.Errorf("events: %s", got)
				}
			}
			audit := h.text(`SELECT string_agg(payload->>'action' || ' ' ||
                    COALESCE(payload->>'reason_code', '-'), ', '
                    ORDER BY created_at, audit_event_id)
                FROM vetchium.audit_events WHERE entity_id = $1
                    AND action = 'admin.moderation-case.decided'`, id)
			want := "hide V101, restore -, hide V101, delete V101"
			if audit != want {
				t.Errorf("audit: %s", audit)
			}
			if got := h.text(`SELECT count(*)::text
                FROM vetchium.moderation_notices AS n
                JOIN vetchium.moderation_decisions AS d
                    ON d.decision_id = n.decision_id
                WHERE d.case_id = $1`, id); got != "1" {
				t.Errorf("notices: %s", got)
			}
		})
	}

	// Cleanup takes the deleted posts, and the deleted Article is gone with
	// its image references (MOD-PST-003).
	for _, id := range []string{post, quote, article} {
		if got := h.text(`SELECT (removed_at IS NOT NULL
                AND cleanup_done_at IS NULL)::text
            FROM vetchium.hub_posts WHERE post_id = $1`, id); got != "true" {
			t.Errorf("cleanup of %s waits: %s", id, got)
		}
	}
	if got := h.text(`SELECT count(*)::text FROM vetchium.hub_articles
        WHERE article_id = ANY($1)`, []string{article, unpublished}); got != "0" {
		t.Errorf("articles left: %s", got)
	}
	if got := h.text(`SELECT count(*)::text
        FROM vetchium.hub_article_image_objects
        WHERE object_id::text = $1 AND unreferenced_at IS NULL`, imageID); got != "0" {
		t.Errorf("image still referenced: %s", got)
	}
}

func TestDismissAndRemovedContentIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	author := s.HubUser()
	handle := h.handle(author)
	post := s.Post(author, "post", "live")
	h.report(common.ModerationTargetPost, post, author, "V101", "first")
	h.report(common.ModerationTargetPost, post, author, "V102", "second")
	token := h.admin(view, moderate, remove)
	id := h.open(token, hubURL("u", handle, "posts", post)).CaseID

	h.decide(token, "dismiss-moderation-reports", id, h.get(token, id).Version,
		object{"internal_note": "Nothing wrong"})
	if got := h.caseState(id); !strings.HasPrefix(got, "visible closed ") {
		t.Fatalf("case after dismiss: %s", got)
	}
	if got := h.text(`SELECT string_agg(DISTINCT state, ',')
        FROM vetchium.moderation_reports WHERE case_id = $1`, id); got != "dismissed" {
		t.Errorf("reports: %s", got)
	}

	// A hide ends a new report as actioned (MOD-CAS-002).
	h.report(common.ModerationTargetPost, post, author, "V101", "third")
	h.decide(token, "hide-content", id, h.get(token, id).Version, nil)
	if got := h.text(`SELECT string_agg(state, ',' ORDER BY state)
        FROM vetchium.moderation_reports WHERE case_id = $1`, id); got != "actioned,dismissed,dismissed" {
		t.Errorf("reports: %s", got)
	}

	// The author's removal of hidden words leaves nothing to restore or delete
	// (MOD-PST-007).
	s.Exec(`UPDATE vetchium.hub_posts SET state = 'removed', body = NULL,
            removed_at = now() WHERE post_id = $1`, post)
	found := h.get(token, id)
	if found.Content == nil || !found.Content.WordsRemoved ||
		len(found.AllowedActions) != 0 {
		t.Errorf("removed content: %+v %v", found.Content, found.AllowedActions)
	}
	for _, operation := range []string{"restore-content", "delete-content"} {
		h.refused(token, operation, decision(operation, id, h.get(token, id).Version, nil),
			http.StatusConflict, "moderation-state-conflict")
	}
	h.refused(token, "hide-content",
		decision("hide-content", "00000000-0000-7000-8000-000000000000", 1, nil),
		http.StatusNotFound, "moderation-case-not-found")
}

func TestDecisionPermissionsAndRaceIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	author := s.HubUser()
	post := s.Post(author, "post", "live")
	viewer := h.admin(view)
	moderator := h.admin(moderate)
	deleter := h.admin(remove)
	id := h.open(moderator, hubURL("u", h.handle(author), "posts", post)).CaseID

	for _, token := range []string{viewer, deleter} {
		h.refused(token, "hide-content", decision("hide-content", id, 1, nil),
			http.StatusForbidden, "admin-permission-required")
	}

	// Two administrators decide the same version at once: one wins.
	statuses := make([]int, 2)
	var group sync.WaitGroup
	for index, token := range []string{moderator, h.admin(moderate)} {
		group.Add(1)
		go func() {
			defer group.Done()
			statuses[index], _ = h.post(
				token, "hide-content", decision("hide-content", id, 1, nil))
		}()
	}
	group.Wait()
	if statuses[0]+statuses[1] != http.StatusNoContent+http.StatusConflict {
		t.Fatalf("statuses %v", statuses)
	}
	if got := h.caseState(id); got != "hidden closed 2 0" {
		t.Fatalf("case: %s", got)
	}
	h.refused(moderator, "delete-content", decision("delete-content", id, 2, nil),
		http.StatusForbidden, "admin-permission-required")
	h.decide(deleter, "delete-content", id, 2, nil)

}
