package workers

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/appconfig"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/shardtest"
)

// One run warns every due account, also where a number holds more than one
// batch. The renewals in front get no notice and do not hold the others back,
// and a recorded notice takes its account out of the candidates until the next
// lead is due.
func TestWarnHubSubscriptionExpiryDrainsEveryNumberIntegration(t *testing.T) {
	owner, app := integrationPools(t)
	ctx := context.Background()

	// Far from every other test's periods.
	at := time.Date(2090, time.March, 1, 12, 0, 0, 0, time.UTC)
	const (
		renewals = subscriptionExpiryBatchSize
		ending   = subscriptionExpiryBatchSize + 30
	)
	marker, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	suffix := "@" + dbvalue.FormatUUID(marker) + ".example"
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM vetchium.hub_email_outbox
             WHERE position($1 IN recipient_email_address) > 0`,
			`DELETE FROM vetchium.audit_events WHERE entity_id IN (
                 SELECT hub_user_did::text FROM vetchium.hub_users
                 WHERE position($1 IN email_address) > 0)`,
			`DELETE FROM vetchium.hub_users
             WHERE position($1 IN email_address) > 0`,
		} {
			if _, err := owner.Exec(ctx, sql, suffix); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})

	// add seeds count accounts of number, whose periods end after in.
	add := func(
		number int32, name, scheduled string, interval pgtype.Text,
		in time.Duration, count int,
	) {
		t.Helper()
		for range count {
			did, err := dbvalue.NewUUIDv7(time.Now())
			if err != nil {
				t.Fatal(err)
			}
			email := name + "-" + dbvalue.FormatUUID(did) + suffix
			if _, err := owner.Exec(ctx, `INSERT INTO vetchium.hub_users (
                    hub_user_did, handle, email_address, email_digest,
                    display_name, password_hash, resident_country,
                    hub_plan_oid, subscription_billing_interval,
                    subscription_anchor_at, subscription_period_start,
                    subscription_period_end, scheduled_hub_plan_oid,
                    scheduled_billing_interval, country_shard_id)
                VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Ada',
                    'test-hash', 'DE', 'hub-silver-tier', 'month', $4, $4,
                    $5, $6, $7, $8)`,
				did, contactHandle(did), email, at.Add(-24*time.Hour),
				at.Add(in), scheduled, interval, number); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, number := range []int32{1, 2} {
		add(number, "renewal", "hub-silver-tier", dbvalue.Text("year"),
			2*24*time.Hour, renewals)
		add(number, "ending", "hub-free-tier", pgtype.Text{},
			3*24*time.Hour, ending)
	}

	worker := New(app, slog.New(slog.NewTextHandler(io.Discard, nil)), "sgp",
		appconfig.Workers{}, appconfig.Marketplace{}, appconfig.Retention{},
		&HubEmailDelivery{Keys: shardtest.Keys{}}, nil, nil)
	warned := func(number int32) (count int) {
		t.Helper()
		if err := owner.QueryRow(ctx, `SELECT count(*)
            FROM vetchium.hub_email_outbox
            WHERE kind = 'subscription-ending' AND country_shard_id = $1
              AND position($2 IN recipient_email_address) > 0`,
			number, suffix).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	candidates := func(number int32, at time.Time) int {
		t.Helper()
		rows, err := sqlc.New(app).ListHubUsersWithEndingSubscriptions(ctx,
			sqlc.ListHubUsersWithEndingSubscriptionsParams{
				CountryShardID: number, At: dbvalue.Timestamp(at),
				AfterPeriodEnd:  dbvalue.Timestamp(at),
				AfterHubUserDid: pgtype.UUID{Valid: true}, BatchSize: 1000,
			})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}

	worker.hubSubscriptionExpiryNow = func() time.Time { return at }
	for range 2 {
		if err := worker.warnHubSubscriptionExpiry(ctx); err != nil {
			t.Fatal(err)
		}
		for _, number := range []int32{1, 2} {
			if got := warned(number); got != ending {
				t.Fatalf("number %d: %d warnings, want %d", number, got, ending)
			}
			if got := candidates(number, at); got != renewals {
				t.Fatalf("number %d: %d candidates, want %d", number, got, renewals)
			}
		}
	}

	// The one-day lead is another notice.
	lastDay := at.Add(2*24*time.Hour + time.Hour)
	if got := candidates(1, lastDay); got != ending {
		t.Fatalf("%d candidates on the last day, want %d", got, ending)
	}
}
