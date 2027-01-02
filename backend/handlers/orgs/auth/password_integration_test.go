package auth_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"backend/handlers/orgs/auth"
	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/middleware"
	orgsruntime "backend/internal/orgs"
	"backend/internal/shardtest"
)

const oldPassword = "Old-password-of-the-owner!1"

type passwordRace struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	server *orgsruntime.Server
	userID pgtype.UUID
	domain string
	hash   string
	token  string
}

func newPasswordRace(t *testing.T) *passwordRace {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	pool := shardtest.OwnerPool(t, databaseURL)
	f := &passwordRace{t: t, ctx: ctx, pool: pool,
		server: &orgsruntime.Server{
			Runtime: apiserver.New(
				pool, slog.New(slog.NewTextHandler(io.Discard, nil))),
			Queries: sqlc.New(pool), TenantID: "sgp", SessionTTL: time.Hour,
		},
	}
	orgDID, userID := f.uuid(), f.uuid()
	text := dbvalue.FormatUUID(orgDID)
	f.userID = userID
	f.domain = "race-" + text[len(text)-12:] + ".example"
	f.token = "session-" + text
	var err error
	if f.hash, err = credentials.HashPassword(oldPassword); err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO vetchium.orgs (org_did, display_name, country,
            default_language, org_state, org_plan_oid)
        VALUES ($1, 'Race', 'DE', 'de-DE', 'active', 'org-free-tier')`, orgDID)
	f.t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE subject_org_did = $1 OR actor_id = $2::text`, orgDID, userID)
		for _, table := range []string{"org_domains", "org_users", "orgs"} {
			if _, err := pool.Exec(ctx, "DELETE FROM vetchium."+table+
				" WHERE org_did = $1", orgDID); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})
	f.exec(`INSERT INTO vetchium.org_users (org_user_id, org_did,
            email_address, org_user_state, preferred_language)
        VALUES ($1, $2, $3, 'active', 'de-DE')`,
		userID, orgDID, "owner@"+f.domain)
	f.exec(`INSERT INTO vetchium.org_user_passwords (org_user_id,
            password_hash) VALUES ($1, $2)`, userID, f.hash)
	f.exec(`INSERT INTO vetchium.org_domains (org_did, domain,
            verification_token, last_verified_at, last_conclusive_at,
            next_check_at)
        VALUES ($1, $2, 'abcdefghijklmnopqrstuvwxyz', now(), now(),
            now() + interval '1 day')`, orgDID, f.domain)
	f.exec(`INSERT INTO vetchium.org_sessions (session_token_hash,
            org_user_id, expires_at, authenticated_at)
        VALUES ($1, $2, now() + interval '1 hour', now())`,
		credentials.TokenHash(f.token), userID)
	return f
}

func (f *passwordRace) uuid() pgtype.UUID {
	f.t.Helper()
	id, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *passwordRace) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *passwordRace) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.ctx, sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// serve runs the request in the background and returns once it has answered
// or waits for a lock.
func (f *passwordRace) serve(
	handler http.Handler, body string,
) <-chan *httptest.ResponseRecorder {
	f.t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/",
		strings.NewReader(body)).WithContext(f.ctx)
	request.Header.Set("Authorization", "Bearer "+f.token)
	request.Header.Set("Content-Type", "application/json")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		done <- response
	}()
	for len(done) == 0 && f.count(`SELECT count(*)::int FROM pg_stat_activity
        WHERE datname = current_database() AND wait_event_type = 'Lock'`) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	return done
}

// otherSessions counts the sessions beside the one that changes the password.
func (f *passwordRace) otherSessions() int {
	f.t.Helper()
	return f.count(`SELECT count(*)::int FROM vetchium.org_sessions
        WHERE org_user_id = $1 AND session_token_hash <> $2`,
		f.userID, credentials.TokenHash(f.token))
}

// The sign-in is open, as the handler's transaction is, when the change starts.
func TestPasswordChangeEndsASessionThatRacesItIntegration(t *testing.T) {
	f := newPasswordRace(t)
	signingIn, err := f.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signingIn.Rollback(context.Background()) }()
	q := sqlc.New(signingIn)
	if _, err := q.LockOrgUserCredentialMutation(f.ctx, f.userID); err != nil {
		t.Fatal(err)
	}
	if _, err := q.CreateOrgSession(f.ctx, sqlc.CreateOrgSessionParams{
		OrgUserID: f.userID, VerifiedPasswordHash: f.hash,
		SessionTokenHash: credentials.TokenHash("raced-" + f.domain),
		ExpiresAt:        dbvalue.Timestamp(time.Now().Add(time.Hour)),
		TenantID:         "sgp",
	}); err != nil {
		t.Fatal(err)
	}

	done := f.serve(
		middleware.OrgAuth(f.server)(auth.ChangePassword(f.server)),
		`{"new_password":"New-password-of-the-owner!2"}`)
	if err := signingIn.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
	if response := <-done; response.Code != http.StatusNoContent {
		t.Fatalf("change = %d %s", response.Code, response.Body)
	}
	if n := f.otherSessions(); n != 0 {
		t.Fatalf("sessions left of the old password = %d, want 0", n)
	}
}

// Vetchium's suspension is open when a sign-in with the right password
// arrives: the sign-in waits for it, and leaves no session (MOD-ORG-001).
func TestSignInDuringASuspensionMakesNoSessionIntegration(t *testing.T) {
	f := newPasswordRace(t)
	suspending, err := f.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = suspending.Rollback(context.Background()) }()
	var orgDID pgtype.UUID
	if err := suspending.QueryRow(f.ctx, `SELECT org_did
        FROM vetchium.org_users WHERE org_user_id = $1`,
		f.userID).Scan(&orgDID); err != nil {
		t.Fatal(err)
	}
	q := sqlc.New(suspending)
	if _, err := q.LockModerationOrg(f.ctx, orgDID); err != nil {
		t.Fatal(err)
	}
	if _, err := q.LockModerationOrgUsers(f.ctx, orgDID); err != nil {
		t.Fatal(err)
	}
	if _, err := q.SuspendModerationOrg(f.ctx, orgDID); err != nil {
		t.Fatal(err)
	}

	done := f.serve(auth.Login(f.server), `{"domain":"`+f.domain+
		`","email_address":"owner@`+f.domain+
		`","password":"`+oldPassword+`"}`)
	if err := suspending.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
	if response := <-done; response.Code != http.StatusUnauthorized {
		t.Fatalf("sign-in = %d %s", response.Code, response.Body)
	}
	if n := f.count(`SELECT count(*)::int FROM vetchium.org_sessions
        WHERE org_user_id = $1`, f.userID); n != 0 {
		t.Fatalf("sessions of a suspended Org = %d, want 0", n)
	}
}

// The change is open when a sign-in with the old password arrives.
func TestSignInDuringAPasswordChangeIsRefusedIntegration(t *testing.T) {
	f := newPasswordRace(t)
	changing, err := f.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = changing.Rollback(context.Background()) }()
	q := sqlc.New(changing)
	if _, err := q.LockOrgUserCredentialMutation(f.ctx, f.userID); err != nil {
		t.Fatal(err)
	}
	if _, err := q.ChangeOrgPassword(f.ctx, sqlc.ChangeOrgPasswordParams{
		PasswordHash: "new-hash", OrgUserID: f.userID,
		CurrentOrgSessionID: f.uuid(), TenantID: "sgp",
	}); err != nil {
		t.Fatal(err)
	}

	done := f.serve(auth.Login(f.server), `{"domain":"`+f.domain+
		`","email_address":"owner@`+f.domain+
		`","password":"`+oldPassword+`"}`)
	if err := changing.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
	if response := <-done; response.Code != http.StatusUnauthorized {
		t.Fatalf("sign-in = %d %s", response.Code, response.Body)
	}
	if n := f.otherSessions(); n != 0 {
		t.Fatalf("sessions of the old password = %d, want 0", n)
	}
}
