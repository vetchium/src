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

	"github.com/jackc/pgx/v5/pgxpool"

	"backend/handlers/admin/auth"
	adminruntime "backend/internal/admin"
	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/middleware"
)

// The sign-in is open, as its statement is, when the change starts.
func TestPasswordChangeEndsASessionThatRacesItIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	id, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token := "session-" + dbvalue.FormatUUID(id)
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO vetchium.admin_users (admin_user_id, email_address,
            display_name, password_hash)
        VALUES ($1, $2, 'Race', 'old-hash')`,
		id, "race-"+dbvalue.FormatUUID(id)+"@example.com")
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE actor_id = $1::text`, id)
		if _, err := pool.Exec(ctx, `DELETE FROM vetchium.admin_users
            WHERE admin_user_id = $1`, id); err != nil {
			t.Errorf("clean up: %v", err)
		}
	})
	exec(`INSERT INTO vetchium.admin_sessions (session_token_hash,
            admin_user_id, expires_at, authenticated_at)
        VALUES ($1, $2, now() + interval '1 hour', now())`,
		credentials.TokenHash(token), id)

	signingIn, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signingIn.Rollback(context.Background()) }()
	if _, err := sqlc.New(signingIn).CreateAdminSession(ctx,
		sqlc.CreateAdminSessionParams{
			AdminUserID: id, VerifiedPasswordHash: "old-hash",
			SessionTokenHash: credentials.TokenHash("raced-" + token),
			ExpiresAt:        dbvalue.Timestamp(time.Now().Add(time.Hour)),
			TenantID:         "sgp",
		}); err != nil {
		t.Fatal(err)
	}

	s := &adminruntime.Server{
		Runtime: apiserver.New(
			pool, slog.New(slog.NewTextHandler(io.Discard, nil))),
		Queries: sqlc.New(pool), TenantID: "sgp",
	}
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
		`{"new_password":"New-password-of-the-admin!2"}`)).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response := httptest.NewRecorder()
		middleware.AdminAuth(s)(auth.ChangePassword(s)).
			ServeHTTP(response, request)
		done <- response
	}()
	for len(done) == 0 && count(`SELECT count(*)::int FROM pg_stat_activity
        WHERE datname = current_database() AND wait_event_type = 'Lock'`) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if err := signingIn.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if response := <-done; response.Code != http.StatusNoContent {
		t.Fatalf("change = %d %s", response.Code, response.Body)
	}
	if n := count(`SELECT count(*)::int FROM vetchium.admin_sessions
        WHERE admin_user_id = $1 AND session_token_hash <> $2`,
		id, credentials.TokenHash(token)); n != 0 {
		t.Fatalf("sessions left of the old password = %d, want 0", n)
	}
}
