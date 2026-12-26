package auditlogs

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	auditlogs "github.com/vetchium/src/typespec/admin/audit-logs"
	"github.com/vetchium/src/typespec/common"

	adminruntime "backend/internal/admin"
	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

// The list shows an event wherever it occurred (CS-TBL-004).
func TestListShowsEventsOfAnotherTenantIntegration(t *testing.T) {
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
	// A time of its own keeps other events out of the page.
	at := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC).
		Add(time.Duration(time.Now().UnixNano() % int64(24*time.Hour))).
		Truncate(time.Second)
	// The list takes one person filter at least, here an Org user.
	email := "audit-" + dbvalue.FormatUUID(id) + "@audit.example"
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO vetchium.orgs (org_did, display_name, country,
            default_language, org_state, org_plan_oid)
        VALUES ($1, 'Audit', 'DE', 'de-DE', 'active', 'org-free-tier')`, id)
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE audit_event_id = $1`, id)
		for _, table := range []string{"org_users", "orgs"} {
			if _, err := pool.Exec(ctx, "DELETE FROM vetchium."+table+
				" WHERE org_did = $1", id); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})
	exec(`INSERT INTO vetchium.org_users (org_user_id, org_did,
            email_address, org_user_state, preferred_language)
        VALUES ($1, $1, $2, 'active', 'de-DE')`, id, email)
	exec(`INSERT INTO vetchium.audit_events (audit_event_id, created_at,
            tenant_id, action, entity_type, entity_id, actor_type, actor_id,
            source)
        VALUES ($1, $2, 'another-tenant', 'org.password.changed', 'org_user',
            $3, 'org_user', $3, 'orgs-api')`, id, at, dbvalue.FormatUUID(id))
	s := &adminruntime.Server{
		Runtime: apiserver.New(
			pool, slog.New(slog.NewTextHandler(io.Discard, nil))),
		Queries: sqlc.New(pool), TenantID: "sgp",
	}
	address := common.EmailAddress(email)
	w := call(t, ListAuditEvents(s), auditlogs.ListRequest{
		OrgUserEmail: &address,
		StartAt:      at.Add(-time.Second).Format(time.RFC3339),
		EndAt:        at.Add(time.Second).Format(time.RFC3339),
	})
	if w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	var response auditlogs.ListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	want := dbvalue.FormatUUID(id)
	for _, event := range response.Events {
		if event.AuditEventID == want {
			return
		}
	}
	t.Fatalf("event of another tenant is missing: %s", w.Body.String())
}
