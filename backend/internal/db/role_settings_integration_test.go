package db

import (
	"context"
	"net/url"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// The scratch databases are bootstrapped with this password
// (db/scratch-postgres.sh).
const scratchAppPassword = "check-app-password"

func TestApplicationRoleTimeouts(t *testing.T) {
	// setconfig keeps the text given to ALTER ROLE; SHOW normalizes it.
	type setting struct{ name, configured, shown string }
	want := []setting{
		{"statement_timeout", "30s", "30s"},
		{"lock_timeout", "10s", "10s"},
		{"idle_in_transaction_session_timeout", "60s", "1min"},
	}
	for _, environment := range []string{
		"TENANT_DATABASE_URL", "GLOBAL_DATABASE_URL",
	} {
		t.Run(environment, func(t *testing.T) {
			ownerURL := os.Getenv(environment)
			if ownerURL == "" {
				t.Skip(environment + " is not set")
			}
			ctx := context.Background()

			owner, err := pgx.Connect(ctx, ownerURL)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = owner.Close(ctx) })
			var configured []string
			if err := owner.QueryRow(ctx,
				`SELECT coalesce(s.setconfig, '{}')
				 FROM pg_roles AS r
				 JOIN pg_db_role_setting AS s ON s.setrole = r.oid
				 JOIN pg_database AS d ON d.oid = s.setdatabase
				 WHERE r.rolname = 'vetchium_app'
				   AND d.datname = current_database()`,
			).Scan(&configured); err != nil {
				t.Fatal(err)
			}
			for _, w := range want {
				if !slices.Contains(configured, w.name+"="+w.configured) {
					t.Errorf("vetchium_app settings = %v, want %s=%s",
						configured, w.name, w.configured)
				}
			}

			// The owner role runs migrations and fixtures, which may exceed
			// the application's limits.
			var ownerStatement string
			if err := owner.QueryRow(ctx, `SHOW statement_timeout`).
				Scan(&ownerStatement); err != nil {
				t.Fatal(err)
			}
			if ownerStatement != "0" {
				t.Errorf("owner statement_timeout = %q, want 0", ownerStatement)
			}

			appURL, err := url.Parse(ownerURL)
			if err != nil {
				t.Fatal(err)
			}
			appURL.User = url.UserPassword("vetchium_app", scratchAppPassword)
			app, err := pgx.Connect(ctx, appURL.String())
			if err != nil {
				t.Skipf("cannot sign in as vetchium_app: %v", err)
			}
			t.Cleanup(func() { _ = app.Close(ctx) })
			for _, w := range want {
				var got string
				if err := app.QueryRow(ctx, `SELECT current_setting($1)`, w.name).
					Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != w.shown {
					t.Errorf("application connection %s = %q, want %q",
						w.name, got, w.shown)
				}
			}
		})
	}
}
