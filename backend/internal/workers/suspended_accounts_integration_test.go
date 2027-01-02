package workers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/appconfig"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/email"
	"backend/internal/federation/commands"
	"backend/internal/moderation/moderationtest"
	"backend/internal/shardtest"
)

// recordingSender runs each request's Prepare as the sender does and keeps the
// requests that it would send.
type recordingSender struct {
	f    *postsFixture
	sent []commands.Request
}

func (s *recordingSender) Send(
	ctx context.Context, request commands.Request,
) (commands.Outcome, error) {
	tx, err := s.f.app.Begin(ctx)
	if err != nil {
		return commands.Outcome{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	refused, err := request.Prepare(ctx, tx, pgtype.UUID{})
	if errors.Is(err, commands.ErrNothingToSend) {
		return commands.Outcome{State: commands.StateSucceeded}, nil
	}
	if err != nil || refused != nil {
		return commands.Outcome{}, errors.Join(err, errors.New("refused"))
	}
	s.sent = append(s.sent, request)
	return commands.Outcome{State: commands.StatePending}, nil
}

// suspendedUser seeds a disabled Hub user with the case and decision that
// suspended it.
func (f *postsFixture) suspendedUser() pgtype.UUID {
	f.t.Helper()
	did := f.newUser()
	caseID, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	decisionID, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`UPDATE vetchium.hub_users SET hub_user_state = 'disabled'
        WHERE hub_user_did = $1`, did)
	f.exec(`INSERT INTO vetchium.moderation_cases (case_id, target_type,
            target_key, owner_did, status, current_decision_id)
        VALUES ($1, 'hub_user', $2, $3, 'suspended', $4)`,
		caseID, dbvalue.FormatUUID(did), did, decisionID)
	f.exec(`INSERT INTO vetchium.moderation_decisions (decision_id, case_id,
            action, reason_code, decided_by_admin_user_id, decided_by_email)
        VALUES ($1, $2, 'suspend', 'V101', $1, 'admin@example.com')`,
		decisionID, caseID)
	f.t.Cleanup(func() {
		_, _ = f.owner.Exec(context.Background(),
			`DELETE FROM vetchium.moderation_cases WHERE case_id = $1`, caseID)
	})
	return did
}

func (f *postsFixture) application(did pgtype.UUID, number int, status string) {
	f.t.Helper()
	f.exec(`INSERT INTO vetchium.hub_application_projections (projection_id,
            hub_user_did, org_did, org_domain, org_display_name,
            opening_number, opening_title, application_number, hub_status,
            pending_actions, applied_at, last_activity_at)
        VALUES (gen_random_uuid(), $1, $1, 'suspended.example', 'Org',
            $2, 'Opening', 1, $3, '{}', now(), now())`, did, number, status)
}

// The job withdraws the open Applications of a suspended user, under one key
// for each, and none of a user who was reinstated before it ran
// (MOD-USR-005).
func TestWithdrawSuspendedApplicationsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	suspended := f.suspendedUser()
	f.application(suspended, 1, "applied")
	f.application(suspended, 2, "offered")
	f.application(suspended, 3, "not_selected")
	sender := &recordingSender{f: f}
	worker := &Worker{applicationDB: f.app, withdrawals: sender}

	// The job reads every suspended user of the shared database.
	keys := func() []string {
		sender.sent = nil
		if err := worker.withdrawSuspendedApplications(f.ctx); err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, request := range sender.sent {
			if request.Owner.ID == dbvalue.FormatUUID(suspended) {
				keys = append(keys, string(request.IdempotencyKey))
			}
		}
		return keys
	}
	first := keys()
	if len(first) != 2 || first[0] == first[1] {
		t.Fatalf("keys = %v", first)
	}
	// Until the Org's event closes them, a second run sends the same keys.
	second := keys()
	if len(second) != 2 || second[0] != first[0] || second[1] != first[1] {
		t.Fatalf("second run keys = %v, want %v", second, first)
	}

	// Reinstated between the list and the send.
	rows, err := sqlc.New(f.app).ListSuspendedHubApplications(f.ctx,
		sqlc.ListSuspendedHubApplicationsParams{
			CountryShardID:    shardtest.Number,
			AfterProjectionID: pgtype.UUID{Valid: true},
			PageLimit:         1000,
		})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE vetchium.hub_users SET hub_user_state = 'active'
        WHERE hub_user_did = $1`, suspended)
	sender.sent = nil
	for _, row := range rows {
		if row.HubUserDid != suspended {
			continue
		}
		if err := worker.withdrawApplication(
			f.ctx, shardtest.Number, row); err != nil {
			t.Fatal(err)
		}
	}
	if len(sender.sent) != 0 {
		t.Errorf("sent for a reinstated user: %d", len(sender.sent))
	}
}

// A suspended user's pending commands wait, except a withdrawal
// (MOD-USR-001, MOD-USR-005).
func TestRecoveryHoldsASuspendedUsersCommandsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	suspended := f.suspendedUser()
	owner := dbvalue.FormatUUID(suspended)
	t.Cleanup(func() {
		_, _ = f.owner.Exec(context.Background(),
			`DELETE FROM vetchium.federation_operations
             WHERE owner_principal_id = $1`, owner)
	})
	for _, kind := range []string{"hub-follow-set", "hub-withdraw"} {
		f.exec(`INSERT INTO vetchium.federation_operations (operation_id,
                command_id, kind, target_authority, aggregate_id,
                owner_principal_type, owner_principal_id, idempotency_key,
                request_digest, payload_bytes, expires_at,
                authority_principal_type, authority_principal_did)
            VALUES (gen_random_uuid(), gen_random_uuid(), $1, 'tenant', $2,
                'hub_user', $2, $2, sha256('x'), '{}',
                now() + interval '1 hour', 'hub_user', $3)`,
			kind, owner, suspended)
	}
	recoverable := func() (kinds []string) {
		rows, err := sqlc.New(f.app).ListRecoverableFederationCommands(f.ctx,
			sqlc.ListRecoverableFederationCommandsParams{
				CountryShardID: shardtest.Number, BatchSize: 10000,
			})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.OwnerPrincipalID == owner {
				kinds = append(kinds, row.Kind)
			}
		}
		return kinds
	}
	if got := recoverable(); len(got) != 1 || got[0] != "hub-withdraw" {
		t.Fatalf("recoverable while suspended: %v", got)
	}
	f.exec(`UPDATE vetchium.hub_users SET hub_user_state = 'active'
        WHERE hub_user_did = $1`, suspended)
	if got := recoverable(); len(got) != 2 {
		t.Errorf("recoverable after reinstatement: %v", got)
	}
}

// The pending commands of a user of an Org that Vetchium suspended wait
// (MOD-ORG-001). A lost domain holds none.
func TestRecoveryHoldsASuspendedOrgsCommandsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	org := moderationtest.New(t, f.owner, shardtest.Number).Org("active")
	owner := dbvalue.FormatUUID(org.UserID())
	t.Cleanup(func() {
		_, _ = f.owner.Exec(context.Background(),
			`DELETE FROM vetchium.federation_operations
             WHERE owner_principal_id = $1`, owner)
	})
	f.exec(`INSERT INTO vetchium.federation_operations (operation_id,
            command_id, kind, target_authority, aggregate_id,
            owner_principal_type, owner_principal_id, idempotency_key,
            request_digest, payload_bytes, expires_at,
            authority_principal_type, authority_principal_did)
        VALUES (gen_random_uuid(), gen_random_uuid(), 'engagement-accept',
            'tenant', $1, 'org_user', $1, $1, sha256('x'), '{}',
            now() + interval '1 hour', 'org', gen_random_uuid())`, owner)
	recoverable := func() (found int) {
		rows, err := sqlc.New(f.app).ListRecoverableFederationCommands(f.ctx,
			sqlc.ListRecoverableFederationCommandsParams{
				CountryShardID: shardtest.Number, BatchSize: 10000,
			})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.OwnerPrincipalID == owner {
				found++
			}
		}
		return found
	}
	for state, want := range map[string]int{
		"active": 1, "suspended": 1, "admin_suspended": 0,
	} {
		f.exec(`UPDATE vetchium.orgs SET org_state = $2::text::vetchium.org_state,
                suspended_at = CASE WHEN $2::text = 'suspended' THEN now() END
            WHERE org_did = $1`, org.DID, state)
		if got := recoverable(); got != want {
			t.Errorf("recoverable while %s = %d, want %d", state, got, want)
		}
	}
}

// A dropped notice is audited, so it leaves the queue and the next notice is
// still queued (MOD-USR-006).
func TestMessageNoticeOfASuspendedUserIsDroppedIntegration(t *testing.T) {
	f := newPostsFixture(t)
	disabled, active := f.suspendedUser(), f.newUser()
	address := "posts-" + dbvalue.FormatUUID(active) + "@example.com"
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.hub_email_outbox
            WHERE recipient_email_address = $1`, address)
		_, _ = f.owner.Exec(context.Background(),
			`DELETE FROM vetchium.audit_events WHERE entity_id = $1`,
			dbvalue.FormatUUID(disabled))
	})
	for _, did := range []pgtype.UUID{disabled, active} {
		f.exec(`INSERT INTO vetchium.hub_message_notices
            (hub_user_did, agency_display_name) VALUES ($1, 'Agency')`, did)
	}
	renderer, err := email.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	sent := mailbox{}
	worker := New(f.app, slog.New(slog.NewTextHandler(io.Discard, nil)), "sgp",
		appconfig.Workers{}, appconfig.Marketplace{}, appconfig.Retention{},
		&HubEmailDelivery{
			TenantID: "sgp", Renderer: renderer, Sender: sent,
			LeaseTTL: time.Minute, MaxAttempts: 3,
			PublicBaseURL: "https://hub.example", Location: "singapore",
			Shards: anyShard{}, Keys: shardtest.Keys{},
		}, nil, nil)
	if err := worker.queueHubMessageEmails(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := worker.deliverHubEmail(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_message_notices
        WHERE hub_user_did = ANY($1)`,
		[]pgtype.UUID{disabled, active}); got != "0" {
		t.Errorf("notices left: %s", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.audit_events
        WHERE action = 'hub.message.notice-dropped' AND entity_id = $1`,
		dbvalue.FormatUUID(disabled)); got != "1" {
		t.Errorf("audit events: %s", got)
	}
	if sent[address] == "" {
		t.Error("the active user's email was not sent")
	}
}
