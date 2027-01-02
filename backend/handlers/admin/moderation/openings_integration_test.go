package moderation_test

import (
	"context"
	"strconv"
	"testing"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands/commandtest"
	"backend/internal/moderation/moderationtest"
)

// The refusals of the writes on a hidden Opening are tested beside each
// portal's handlers; this is what the three decisions themselves do.
func TestDecideOpeningIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	org := s.Org("active")
	t.Cleanup(func() {
		ctx := context.Background()
		prefix := dbvalue.FormatUUID(org.DID) + "%"
		_, _ = h.owner.Exec(ctx, `DELETE FROM vetchium.federation_outbox
            WHERE aggregate_id LIKE $1`, prefix)
		_, _ = h.owner.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE entity_id LIKE $1`, prefix)
	})
	admin := h.admin(view, moderate, remove)
	queries := sqlc.New(h.app)
	public := func(number int) bool {
		row, err := queries.GetPublicOrgOpening(context.Background(),
			sqlc.GetPublicOrgOpeningParams{
				Domain: org.Domain, OpeningNumber: int32(number),
			})
		if err != nil {
			t.Fatal(err)
		}
		return row.OpeningJson != "null"
	}
	reference := func(number int) string {
		return hubURL("org", org.Domain, "openings", strconv.Itoa(number))
	}
	states := func(f moderationtest.HiringOpening) string {
		return h.text(`SELECT string_agg(application_state::text, ' '
                ORDER BY application_number)
            FROM vetchium.org_applications WHERE org_opening_id = $1`, f.ID)
	}
	// What no Org user did, with who did it.
	history := func(f moderationtest.HiringOpening) string {
		return h.text(`SELECT COALESCE(string_agg(action::text || ':' ||
                actor_kind::text, ' ' ORDER BY action::text), '-')
            FROM vetchium.org_opening_history
            WHERE org_opening_id = $1 AND actor_kind <> 'org_user'`, f.ID)
	}
	// state, live title, live description, content rows, and request state.
	opening := func(f moderationtest.HiringOpening) string {
		return h.text(`SELECT o.opening_state::text || ' ' || c.title || ' ' ||
                COALESCE(c.description, '-') || ' ' ||
                (SELECT count(*) FROM vetchium.org_opening_contents
                    WHERE org_opening_id = o.org_opening_id)::text || ' ' ||
                (SELECT request_state::text FROM vetchium.org_opening_requests
                    WHERE org_opening_id = o.org_opening_id)
            FROM vetchium.org_openings AS o
            JOIN vetchium.org_opening_contents AS c
                ON c.org_opening_id = o.org_opening_id AND c.slot = 'live'
            WHERE o.org_opening_id = $1`, f.ID)
	}

	found := func() int {
		rows, err := queries.SearchOpenings(context.Background(),
			sqlc.SearchOpeningsParams{
				OrgDomain: dbvalue.Text(org.Domain), PageSize: 10,
			})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}

	published := s.HiringOpening(org, 1, "published")
	opened := h.open(admin, reference(1))
	if !public(1) || found() != 1 {
		t.Fatal("reads miss the Opening before the hide")
	}
	h.decide(admin, "hide-content", opened.CaseID, 1, nil)
	if public(1) || found() != 0 {
		t.Fatal("reads show a hidden Opening")
	}

	// An offer whose deadline passes while hidden stays open, and a restore
	// gives back the hidden time.
	s.Exec(`UPDATE vetchium.org_openings
        SET moderation_hidden_at = now() - interval '3 days'
        WHERE org_opening_id = $1`, published.ID)
	s.Exec(`UPDATE vetchium.org_application_offers AS f
        SET respond_by = now() - interval '1 day',
            extended_at = now() - interval '4 days'
        FROM vetchium.org_applications AS a
        WHERE a.org_application_id = f.org_application_id
          AND a.org_opening_id = $1`, published.ID)
	due, err := queries.LockDueOrgApplicationOffers(
		context.Background(), commandtest.Initiator)
	if err != nil {
		t.Fatal(err)
	}
	offered := h.text(`SELECT org_application_id::text
        FROM vetchium.org_applications
        WHERE org_opening_id = $1 AND application_number = $2`,
		published.ID, moderationtest.ApplicationOffered)
	for _, id := range due {
		if dbvalue.FormatUUID(id) == offered {
			t.Fatal("a hidden Opening's offer is due to expire")
		}
	}
	h.decide(admin, "restore-content", opened.CaseID, 2, nil)
	if !public(1) {
		t.Fatal("public read misses the restored Opening")
	}
	restored := h.text(`SELECT (f.respond_by > now() + interval '1 day')::text
            || ' ' || a.version || ' ' || (SELECT h.actor_kind::text
                FROM vetchium.org_application_history AS h
                WHERE h.org_application_id = a.org_application_id
                  AND h.action = 'offer_deadline_moved')
        FROM vetchium.org_application_offers AS f
        JOIN vetchium.org_applications AS a USING (org_application_id)
        WHERE a.org_application_id = $1::uuid`, offered)
	if restored != "true 2 admin" {
		t.Fatalf("offer after restore = %s", restored)
	}

	h.decide(admin, "hide-content", opened.CaseID, 3, nil)
	h.decide(admin, "delete-content", opened.CaseID, 4, nil)
	if got, want := states(published), "not_progressing not_progressing "+
		"not_progressing not_progressing not_progressing"; got != want {
		t.Fatalf("applications after delete = %s", got)
	}
	if got := opening(published); got != "closed Removed Opening - 1 cancelled" {
		t.Fatalf("Opening after delete = %s", got)
	}
	if public(1) {
		t.Fatal("public read shows a deleted Opening")
	}
	if got := history(published); got != "cancelled:admin deleted:admin" {
		t.Fatalf("history after delete = %s", got)
	}
	// Every application is reported again with the deleted mark.
	if got := h.text(`SELECT count(DISTINCT aggregate_id)::text
        FROM vetchium.federation_outbox
        WHERE aggregate_id LIKE $1
          AND (convert_from(payload_bytes, 'UTF8')::jsonb
              ->> 'opening_deleted')::boolean`,
		dbvalue.FormatUUID(org.DID)+":1:%"); got != "5" {
		t.Fatalf("applications reported as deleted = %s", got)
	}

	// A hidden Opening expires all the same (MOD-OPN-005).
	expiring := s.HiringOpening(org, 5, "published")
	opened = h.open(admin, reference(5))
	h.decide(admin, "hide-content", opened.CaseID, 1, nil)
	s.Exec(`UPDATE vetchium.org_openings
        SET created_at = now() - interval '200 days',
            first_published_at = now() - interval '181 days',
            expires_at = now() - interval '181 days' + interval '180 days'
        WHERE org_opening_id = $1`, expiring.ID)
	if _, err := sqlc.New(commandtest.OwnerIn(t, commandtest.Initiator)).
		ExpireOrgOpenings(context.Background(), sqlc.ExpireOrgOpeningsParams{
			CountryShardID: commandtest.Initiator, TenantID: "sgp",
		}); err != nil {
		t.Fatal(err)
	}
	if got := opening(expiring); got != "expired Engineer Build things 1 cancelled" {
		t.Fatalf("hidden Opening after expiry = %s", got)
	}
	if got := history(expiring); got != "cancelled:system expired:system" {
		t.Fatalf("history after expiry = %s", got)
	}

	// A paused Opening closes; a closed or expired one keeps its state.
	for number, state := range map[int]string{
		2: "paused", 3: "closed", 4: "expired",
	} {
		f := s.HiringOpening(org, number, state)
		opened := h.open(admin, reference(number))
		h.decide(admin, "hide-content", opened.CaseID, 1, nil)
		h.decide(admin, "delete-content", opened.CaseID, 2, nil)
		want := state
		if state == "paused" {
			want = "closed"
		}
		if got := opening(f); got != want+" Removed Opening - 1 cancelled" {
			t.Errorf("%s Opening after delete = %s", state, got)
		}
	}
}
