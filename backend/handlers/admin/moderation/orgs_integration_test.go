package moderation_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands/commandtest"
	"backend/internal/moderation/moderationtest"
	"backend/internal/shardtx"
)

// orgState is the Org's state and whether it records a domain suspension.
func (h *harness) orgState(did pgtype.UUID) string {
	h.t.Helper()
	return h.text(`SELECT org_state::text || ' ' ||
            (suspended_at IS NOT NULL) FROM vetchium.orgs WHERE org_did = $1`,
		did)
}

// orgAccess counts the sessions, second-factor challenges, and password reset
// tokens of an Org's users.
func (h *harness) orgAccess(did pgtype.UUID) string {
	h.t.Helper()
	return h.text(`SELECT
        (SELECT count(*) FROM vetchium.org_sessions AS s
            JOIN vetchium.org_users AS u USING (org_user_id)
            WHERE u.org_did = $1)
        || '/' || (SELECT count(*) FROM vetchium.org_login_challenges AS c
            JOIN vetchium.org_users AS u USING (org_user_id)
            WHERE u.org_did = $1)
        || '/' || (SELECT count(*) FROM vetchium.org_password_reset_tokens AS t
            JOIN vetchium.org_users AS u USING (org_user_id)
            WHERE u.org_did = $1)`, did)
}

func (h *harness) seedOrgAccess(org moderationtest.Org) {
	key := "o-" + dbvalue.FormatUUID(org.DID)
	h.seeded.Exec(`INSERT INTO vetchium.org_sessions
        (org_user_id, session_token_hash, expires_at)
        VALUES ($1, sha256(convert_to($2, 'UTF8')), now() + interval '1 day')`,
		org.UserID(), "s"+key)
	h.seeded.Exec(`INSERT INTO vetchium.org_login_challenges
        (org_user_id, token_hash, expires_at)
        VALUES ($1, sha256(convert_to($2, 'UTF8')), now() + interval '1 hour')`,
		org.UserID(), "c"+key)
	h.seeded.Exec(`INSERT INTO vetchium.org_password_reset_tokens
        (org_user_id, token_hash, expires_at)
        VALUES ($1, sha256(convert_to($2, 'UTF8')), now() + interval '1 hour')`,
		org.UserID(), "r"+key)
}

// orgShown is which of the Hub reads find the Org: its page, Opening search,
// its Listing, and the report of it.
func (h *harness) orgShown(org moderationtest.Org) [4]bool {
	h.t.Helper()
	ctx := context.Background()
	q := sqlc.New(h.app)
	found := func(err error) bool {
		h.t.Helper()
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			h.t.Fatal(err)
		}
		return err == nil
	}
	_, page := q.ListPublicOrgOpenings(ctx, sqlc.ListPublicOrgOpeningsParams{
		Domain: org.Domain, PageSize: 10,
	})
	hits, err := q.SearchOpenings(ctx, sqlc.SearchOpeningsParams{
		OrgDomain: dbvalue.Text(org.Domain), PageSize: 10,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	_, listing := q.GetPublicListing(ctx, sqlc.GetPublicListingParams{
		Domain: org.Domain, CapabilityOid: "sourcing",
		ListingPlanOids: []string{"org-free-tier"},
	})
	_, reportable := q.FindReportableOrg(ctx, sqlc.FindReportableOrgParams{
		OwnerDid: org.DID, Domain: org.Domain,
	})
	return [4]bool{found(page), len(hits) > 0, found(listing), found(reportable)}
}

// signInState is the Org state that a sign-in to org reads with its password
// hash: the state that refuses it once the password is right.
func (h *harness) signInState(org moderationtest.Org) string {
	h.t.Helper()
	found, err := sqlc.New(h.app).GetOrgUserForLogin(context.Background(),
		sqlc.GetOrgUserForLoginParams{
			Domain: org.Domain, EmailAddress: "owner@moderated.example",
		})
	if err != nil {
		h.t.Fatal(err)
	}
	return string(found.OrgState)
}

func TestSuspendOrgIntegration(t *testing.T) {
	h := newHarness(t)
	s := h.seeded
	ctx := context.Background()
	q := sqlc.New(h.app)
	org := s.Org("active")
	s.Exec(`INSERT INTO vetchium.org_user_passwords
        (org_user_id, password_hash) VALUES ($1, 'test-hash')`, org.UserID())
	s.HiringOpening(org, 1, "published")
	s.Exec(`INSERT INTO vetchium.org_listings (org_listing_id, org_did,
            capability_oid, listing_state, headline, description,
            service_worldwide, service_countries, languages, check_types)
        VALUES (gen_random_uuid(), $1, 'sourcing', 'listed', 'Sourcing',
            'We find people', true, '{}', '{}', '{}')`, org.DID)
	h.seedOrgAccess(org)
	shown, hidden := [4]bool{true, true, true, true}, [4]bool{}
	if got := h.orgShown(org); got != shown {
		t.Fatalf("shown before suspension: %v", got)
	}

	moderator := h.admin(view, moderate)
	suspender := h.admin(view, suspend)
	id := h.open(suspender, hubURL("org", org.Domain)).CaseID
	version := func() int32 { return h.get(suspender, id).Version }
	reinstate := func(want string) {
		t.Helper()
		h.decide(suspender, "reinstate-account", id, version(), nil)
		if got := h.orgState(org.DID); got != want {
			t.Errorf("reinstated: %s, want %s", got, want)
		}
	}
	suspendOrg := func() {
		t.Helper()
		h.decide(suspender, "suspend-account", id, version(),
			object{"reason_code": "V101"})
	}
	h.refused(moderator, "suspend-account",
		object{"case_id": id, "version": version(), "reason_code": "V101"},
		403, "admin-permission-required")

	suspendOrg()
	if got := h.orgState(org.DID); got != "admin_suspended false" {
		t.Errorf("suspended: %s", got)
	}
	if got := h.orgAccess(org.DID); got != "0/0/0" {
		t.Errorf("sessions/challenges/resets: %s", got)
	}
	if got := h.orgShown(org); got != hidden {
		t.Errorf("shown while suspended: %v", got)
	}
	// A sign-in finds the user, to say why after the password (MOD-ORG-002).
	if got := h.signInState(org); got != "admin_suspended" {
		t.Errorf("sign-in reads %s", got)
	}
	found, err := q.GetOrgSuspension(ctx, dbvalue.FormatUUID(org.DID))
	if err != nil || found.ReasonCode.String != "V101" {
		t.Errorf("suspension: %q, %v", found.ReasonCode.String, err)
	}

	// Forgot password sends nothing.
	if err := shardtx.Run(ctx, h.app, commandtest.Initiator,
		func(tx pgx.Tx) error {
			queued, err := sqlc.New(tx).CreateOrgPasswordReset(ctx,
				sqlc.CreateOrgPasswordResetParams{
					Domain:       org.Domain,
					EmailAddress: "owner@moderated.example",
					TokenHash:    make([]byte, 32),
					ExpiresAt: dbvalue.Timestamp(
						time.Now().Add(time.Hour)),
					PayloadCiphertext: []byte("reset"), TenantID: "sgp",
					IdempotencyKey: dbvalue.Text("suspended-reset"),
				})
			if queued {
				t.Error("a suspended Org queued a password reset")
			}
			return err
		}); err != nil {
		t.Fatal(err)
	}

	// The domain fails, is released, and is re-claimed (MOD-ORG-004).
	due := func() bool {
		t.Helper()
		s.Exec(`UPDATE vetchium.org_domains SET next_check_at = now()
            WHERE org_did = $1`, org.DID)
		rows, err := q.ListDueOrgDomains(ctx, commandtest.Initiator)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.OrgDid == org.DID {
				return true
			}
		}
		return false
	}
	unchanged := func(step string, done bool, err error) {
		t.Helper()
		if err != nil || !done {
			t.Fatalf("%s: %v, %v", step, done, err)
		}
		if got := h.orgState(org.DID); got != "admin_suspended false" {
			t.Errorf("after %s: %s", step, got)
		}
	}
	if !due() {
		t.Error("the domain of a suspended Org is not checked")
	}
	s.Exec(`UPDATE vetchium.org_domains SET domain_state = 'failing',
            failing_since = now() - interval '60 days' WHERE org_did = $1`,
		org.DID)
	// The domain job's writes, each in a transaction of the Org's number.
	write := func(
		work func(q *sqlc.Queries) (bool, error),
	) (done bool, err error) {
		err = shardtx.Run(ctx, h.app, commandtest.Initiator,
			func(tx pgx.Tx) (err error) {
				done, err = work(sqlc.New(tx))
				return err
			})
		return done, err
	}
	command := commandtest.NewID(t)
	done, err := write(func(q *sqlc.Queries) (bool, error) {
		return q.BeginOrgDomainRelease(ctx, sqlc.BeginOrgDomainReleaseParams{
			DirectoryCommandID: command, OrgDid: org.DID,
			FailingBefore:           dbvalue.Timestamp(time.Now()),
			NoticePayloadCiphertext: []byte("notice"), TenantID: "sgp",
		})
	})
	unchanged("release start", done, err)
	done, err = write(func(q *sqlc.Queries) (bool, error) {
		return q.CompleteOrgDomainRelease(ctx,
			sqlc.CompleteOrgDomainReleaseParams{
				NextCheckAt: dbvalue.Timestamp(time.Now()), OrgDid: org.DID,
				DirectoryCommandID: command, TenantID: "sgp",
				ActorType: "worker", ActorID: dbvalue.Text("test"),
				Source: "workers",
			})
	})
	unchanged("release", done, err)
	if !due() {
		t.Error("a released domain of a suspended Org is not checked")
	}
	if got := h.text(`SELECT count(*)::text FROM vetchium.org_email_outbox
        WHERE recipient_email_address = 'owner@moderated.example'
          AND kind = 'org-suspended'`); got != "0" {
		t.Errorf("domain suspension notices: %s", got)
	}
	// A released domain leaves only a suspended Org to return to.
	reinstate("suspended true")

	// Suspending from a lost domain keeps its record, and a re-claim does not
	// reactivate.
	suspendOrg()
	if got := h.orgState(org.DID); got != "admin_suspended true" {
		t.Errorf("suspended from suspended: %s", got)
	}
	command = commandtest.NewID(t)
	if _, err := write(func(q *sqlc.Queries) (bool, error) {
		return q.BeginOrgDomainReclaim(ctx, sqlc.BeginOrgDomainReclaimParams{
			DirectoryCommandID: command, OrgDid: org.DID, TenantID: "sgp",
			ActorType: "worker", ActorID: dbvalue.Text("test"),
			Source: "workers",
		})
	}); err != nil {
		t.Fatal(err)
	}
	done, err = write(func(q *sqlc.Queries) (bool, error) {
		return q.CompleteOrgDomainReclaim(ctx,
			sqlc.CompleteOrgDomainReclaimParams{
				NextCheckAt: dbvalue.Timestamp(time.Now()), OrgDid: org.DID,
				DirectoryCommandID: command, TenantID: "sgp",
				ActorType: "worker", ActorID: dbvalue.Text("test"),
				Source: "workers",
			})
	})
	if err != nil || !done || h.orgState(org.DID) != "admin_suspended true" {
		t.Errorf("re-claim: %v, %v, %s", done, err, h.orgState(org.DID))
	}
	reinstate("active false")
	if got := h.orgShown(org); got != shown {
		t.Errorf("shown after reinstatement: %v", got)
	}
	// It restores no session; a new sign-in works.
	if got := h.orgAccess(org.DID); got != "0/0/0" {
		t.Errorf("sessions/challenges/resets after reinstatement: %s", got)
	}
	if got := h.signInState(org); got != "active" {
		t.Errorf("sign-in reads %s after reinstatement", got)
	}

	// The state a reinstatement gives for each state of the domain.
	for state, want := range map[string]string{
		"verified": "active false", "failing": "active false",
		"releasing": "suspended true", "released": "suspended true",
		"reclaiming": "suspended true",
	} {
		s.Exec(`UPDATE vetchium.orgs SET org_state = 'active',
                suspended_at = NULL WHERE org_did = $1`, org.DID)
		suspendOrg()
		s.Exec(`UPDATE vetchium.org_domains SET domain_state =
                $2::text::vetchium.org_domain_state,
                failing_since = CASE WHEN $2::text IN ('failing', 'releasing')
                    THEN now() END,
                released_at = CASE WHEN $2::text IN ('released', 'reclaiming')
                    THEN now() END,
                directory_command_id =
                    CASE WHEN $2::text IN ('releasing', 'reclaiming')
                    THEN gen_random_uuid() END
            WHERE org_did = $1`, org.DID, state)
		t.Log(state)
		reinstate(want)
	}
	h.refused(suspender, "reinstate-account",
		object{"case_id": id, "version": version()},
		409, "moderation-state-conflict")
	if got := h.get(suspender, id).TargetType; got != common.ModerationTargetOrg {
		t.Errorf("target: %s", got)
	}
}
