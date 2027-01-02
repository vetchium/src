package moderation_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/postread"
)

// hubAccess counts what lets a Hub user in: sessions, second-factor
// challenges, and password reset tokens.
func (h *harness) hubAccess(did pgtype.UUID) string {
	h.t.Helper()
	return h.text(`SELECT
        (SELECT count(*) FROM vetchium.hub_sessions WHERE hub_user_did = $1)
        || '/' || (SELECT count(*) FROM vetchium.hub_login_challenges
            WHERE hub_user_did = $1)
        || '/' || (SELECT count(*) FROM vetchium.hub_password_reset_tokens
            WHERE hub_user_did = $1)`, did)
}

func (h *harness) userState(did pgtype.UUID) string {
	h.t.Helper()
	return h.text(`SELECT hub_user_state::text FROM vetchium.hub_users
        WHERE hub_user_did = $1`, did)
}

// accountEvents are the account events about did: the number each goes to and
// what it says, oldest first.
func (h *harness) accountEvents(did pgtype.UUID) string {
	h.t.Helper()
	return h.text(`SELECT COALESCE(string_agg(
            destination_country_shard_id || ':' ||
            (convert_from(payload_bytes, 'UTF8')::jsonb ->> 'suspended'), ','
            ORDER BY aggregate_version, destination_country_shard_id), '')
        FROM vetchium.federation_outbox
        WHERE kind = 'hub-account-moderated' AND aggregate_id = $1`,
		dbvalue.FormatUUID(did))
}

func TestSuspendHubUserIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	user := s.HubUser()
	handle := h.handle(user)
	post := s.Post(user, "post", "live")
	t.Cleanup(func() {
		_, _ = h.owner.Exec(context.Background(),
			`DELETE FROM vetchium.federation_outbox WHERE aggregate_id = $1`,
			dbvalue.FormatUUID(user))
		_, _ = h.owner.Exec(context.Background(),
			`DELETE FROM vetchium.country_shards WHERE country_shard_id = 900003`)
	})
	// An event goes to every number of the stored country table.
	s.Exec(`INSERT INTO vetchium.country_shards
        (country_shard_id, data_country, tenant_id, version)
        VALUES (900003, 'DE', 'deu', 1) ON CONFLICT DO NOTHING`)
	s.Exec(`INSERT INTO vetchium.hub_sessions
        (hub_user_did, session_token_hash, expires_at, remembered)
        VALUES ($1, sha256(convert_to($2, 'UTF8')), now() + interval '1 day',
            true)`, user, "s-"+handle)
	s.Exec(`INSERT INTO vetchium.hub_login_challenges
        (hub_user_did, token_hash, expires_at)
        VALUES ($1, sha256(convert_to($2, 'UTF8')), now() + interval '1 hour')`,
		user, "c-"+handle)
	s.Exec(`INSERT INTO vetchium.hub_password_reset_tokens
        (hub_user_did, token_hash, expires_at)
        VALUES ($1, sha256(convert_to($2, 'UTF8')), now() + interval '1 hour')`,
		user, "r-"+handle)
	reader := postread.Reader{Queries: sqlc.New(h.app)}
	threadErr := func() error {
		_, _, err := reader.Thread(context.Background(), user, post, nil, nil,
			s.HubUser(), false, nil, 20, 5)
		return err
	}
	if err := threadErr(); err != nil {
		t.Fatalf("thread before suspension: %v", err)
	}

	moderator := h.admin(view, moderate)
	suspender := h.admin(view, suspend)
	id := h.open(suspender, hubURL("u", handle)).CaseID
	h.report(common.ModerationTargetHubUser, dbvalue.FormatUUID(user), user,
		"V101", "note")
	version := h.get(suspender, id).Version
	request := object{"case_id": id, "version": version, "reason_code": "V101"}
	h.refused(moderator, "suspend-account", request,
		http.StatusForbidden, "admin-permission-required")
	h.refused(suspender, "reinstate-account",
		object{"case_id": id, "version": version},
		http.StatusConflict, "moderation-state-conflict")
	h.decide(suspender, "suspend-account", id, version,
		object{"reason_code": "V101"})

	if got := h.userState(user); got != "disabled" {
		t.Errorf("state: %s", got)
	}
	suspension := func() (string, error) {
		found, err := sqlc.New(h.app).GetHubUserSuspension(
			context.Background(), dbvalue.FormatUUID(user))
		return found.ReasonCode.String, err
	}
	if got, err := suspension(); err != nil || got != "V101" {
		t.Errorf("suspension: %q, %v", got, err)
	}
	if got := h.hubAccess(user); got != "0/0/0" {
		t.Errorf("sessions/challenges/resets: %s", got)
	}
	numbers := h.text(`SELECT string_agg(country_shard_id || ':true', ','
        ORDER BY country_shard_id) FROM vetchium.country_shards`)
	if got := h.accountEvents(user); got != numbers {
		t.Errorf("events %s, want %s", got, numbers)
	}
	if got := h.caseState(id); got != "suspended closed "+
		h.text(`SELECT ($1::integer + 1)::text`, version)+" 0" {
		t.Errorf("case: %s", got)
	}
	if err := threadErr(); !errors.Is(err, postread.ErrPostNotFound) {
		t.Errorf("thread of a suspended owner: %v", err)
	}
	if _, err := reader.QuoteTarget(context.Background(), user, post,
		s.HubUser()); !errors.Is(
		err, postread.ErrPostNotFound) {
		t.Errorf("quote target of a suspended owner: %v", err)
	}
	h.refused(suspender, "suspend-account",
		object{
			"case_id": id, "version": h.get(suspender, id).Version,
			"reason_code": "V101",
		}, http.StatusConflict, "moderation-state-conflict")

	h.decide(suspender, "reinstate-account", id,
		h.get(suspender, id).Version, nil)
	if got := h.userState(user); got != "active" {
		t.Errorf("state: %s", got)
	}
	if got, err := suspension(); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("suspension after reinstatement: %q, %v", got, err)
	}
	// Reinstatement restores no session (MOD-USR-007).
	if got := h.hubAccess(user); got != "0/0/0" {
		t.Errorf("sessions/challenges/resets: %s", got)
	}
	want := h.text(`SELECT string_agg(country_shard_id || ':' || suspended, ','
            ORDER BY round, country_shard_id)
        FROM vetchium.country_shards,
            (VALUES (1, 'true'), (2, 'false')) AS r(round, suspended)`)
	if got := h.accountEvents(user); got != want {
		t.Errorf("events %s, want %s", got, want)
	}
	if err := threadErr(); err != nil {
		t.Errorf("thread after reinstatement: %v", err)
	}
}
