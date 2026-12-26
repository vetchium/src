package aiusage_test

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

	"backend/handlers/admin/aiusage"
	adminruntime "backend/internal/admin"
	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/middleware"
)

// An admin's read of an Org's prompt is filed under the Org's number.
func TestAdminReadOfOrgTextNamesTheOrgsNumberIntegration(t *testing.T) {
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
	uuid := func() pgtype.UUID {
		t.Helper()
		id, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	orgDID, userID, usageID, adminID := uuid(), uuid(), uuid(), uuid()
	text := dbvalue.FormatUUID(orgDID)
	domain := "shard-" + text[len(text)-12:] + ".example"
	token := "session-" + text

	exec(`INSERT INTO vetchium.orgs (org_did, display_name, country,
            default_language, org_state, org_plan_oid, country_shard_id)
        VALUES ($1, 'Shard', 'DE', 'de-DE', 'active', 'org-free-tier', 71)`,
		orgDID)
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE subject_org_did = $1`, orgDID)
		for _, table := range []string{
			"org_ai_usage", "org_domains", "org_users", "orgs",
		} {
			if _, err := pool.Exec(ctx, "DELETE FROM vetchium."+table+
				" WHERE org_did = $1", orgDID); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
		_, _ = pool.Exec(ctx, `DELETE FROM vetchium.admin_users
            WHERE admin_user_id = $1`, adminID)
	})
	exec(`INSERT INTO vetchium.org_users (org_user_id, org_did,
            email_address, org_user_state, preferred_language,
            country_shard_id)
        VALUES ($1, $2, $3, 'active', 'de-DE', 71)`,
		userID, orgDID, "owner@"+domain)
	exec(`INSERT INTO vetchium.org_domains (org_did, domain,
            verification_token, last_verified_at, last_conclusive_at,
            next_check_at, country_shard_id)
        VALUES ($1, $2, 'abcdefghijklmnopqrstuvwxyz', now(), now(),
            now() + interval '1 day', 71)`, orgDID, domain)
	exec(`INSERT INTO vetchium.org_ai_usage (usage_id, org_did, org_user_id,
            operation, model_oid, host_model, input_credits_per_million,
            output_credits_per_million, credits_reserved, idempotency_key,
            country_shard_id)
        VALUES ($1, $2, $3, 'org-draft-opening', 'model', 'host', 1, 1, 1,
            'key', 71)`, usageID, orgDID, userID)
	exec(`INSERT INTO vetchium.org_ai_usage_texts (usage_id,
            request_messages, expires_at, country_shard_id)
        VALUES ($1, '[]', now() + interval '1 day', 71)`, usageID)
	exec(`INSERT INTO vetchium.admin_users (admin_user_id, email_address,
            display_name, password_hash)
        VALUES ($1, $2, 'Reader', 'hash')`, adminID, "reader@"+domain)
	exec(`INSERT INTO vetchium.admin_sessions (session_token_hash,
            admin_user_id, expires_at, authenticated_at)
        VALUES ($1, $2, now() + interval '1 hour', now())`,
		credentials.TokenHash(token), adminID)

	s := &adminruntime.Server{
		Runtime: apiserver.New(
			pool, slog.New(slog.NewTextHandler(io.Discard, nil))),
		Queries: sqlc.New(pool), TenantID: "sgp",
	}
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
		`{"org_domain":"`+domain+`","usage_id":"`+
			dbvalue.FormatUUID(usageID)+`"}`)).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	middleware.AdminAuth(s)(aiusage.GetOrgAIUsageText(s)).
		ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("read = %d %s", response.Code, response.Body)
	}
	var number int32
	if err := pool.QueryRow(ctx, `SELECT country_shard_id
        FROM vetchium.audit_events
        WHERE subject_org_did = $1
          AND action = 'admin.org_ai_usage_text.viewed'`,
		orgDID).Scan(&number); err != nil {
		t.Fatal(err)
	}
	if number != 71 {
		t.Fatalf("audit event number = %d, want 71", number)
	}
}
