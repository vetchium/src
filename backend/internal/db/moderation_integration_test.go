package db

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/shardtest"
)

type moderationTarget struct {
	kind  string
	key   string
	owner pgtype.UUID
}

func newModerationTarget(t *testing.T) moderationTarget {
	t.Helper()
	owner := newTestUUIDv7(t)
	return moderationTarget{
		kind: "hub_user", key: dbvalue.FormatUUID(owner), owner: owner,
	}
}

func newTestUUIDv7(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// report runs the statements of one report in q's transaction.
func report(
	t *testing.T, q *sqlc.Queries, target moderationTarget,
	reporter pgtype.UUID,
) (sqlc.LockModerationCaseRow, sqlc.AddModerationReportRow, error) {
	ctx := context.Background()
	var (
		locked sqlc.LockModerationCaseRow
		added  sqlc.AddModerationReportRow
	)
	if err := q.EnsureModerationCase(ctx, sqlc.EnsureModerationCaseParams{
		CaseID: newTestUUIDv7(t), TargetType: target.kind,
		TargetKey: target.key, OwnerDid: target.owner,
	}); err != nil {
		return locked, added, err
	}
	locked, err := q.LockModerationCase(ctx, sqlc.LockModerationCaseParams{
		TargetType: target.kind, TargetKey: target.key,
		CountryShardID: shardtest.Number,
	})
	if err != nil {
		return locked, added, err
	}
	added, err = q.AddModerationReport(ctx, sqlc.AddModerationReportParams{
		ReportID: newTestUUIDv7(t), CaseID: locked.CaseID,
		ReporterHubUserDid: reporter, ReporterHandle: "reporter",
		ReporterCountryShardID: 102, ReasonCode: "V101",
		TenantID: "tenant-a", ActorType: "hub_user",
		ActorID: dbvalue.FormatUUID(reporter), Source: "test",
	})
	return locked, added, err
}

func TestModerationReportIntegration(t *testing.T) {
	h := newBlocksHarness(t)
	target := newModerationTarget(t)
	first, second := newTestUUIDv7(t), newTestUUIDv7(t)
	add := func(reporter pgtype.UUID, want int64) {
		t.Helper()
		_, added, err := report(t, h.q, target, reporter)
		if err != nil || added.InsertedRows != want || added.AuditRows != want {
			t.Fatalf("report = %+v, %v, want %d rows", added, err, want)
		}
	}
	check := func(state string, version, open, total int32) sqlc.GetModerationCaseRow {
		t.Helper()
		rows, err := h.q.ListModerationCases(h.ctx, sqlc.ListModerationCasesParams{
			PageLimit: 1000,
		})
		if err != nil {
			t.Fatal(err)
		}
		var ids []pgtype.UUID
		for _, row := range rows {
			if row.TargetKey == target.key {
				ids = append(ids, row.CaseID)
			}
		}
		if len(ids) != 1 {
			t.Fatalf("cases of the target = %d, want 1", len(ids))
		}
		row, err := h.q.GetModerationCase(h.ctx, ids[0])
		if err != nil {
			t.Fatal(err)
		}
		if row.State != state || row.Version != version ||
			row.OpenReports != open || row.TotalReports != total {
			t.Fatalf("case = %+v, want %s v%d %d/%d",
				row, state, version, open, total)
		}
		return row
	}

	add(first, 1)
	check("open", 2, 1, 1)
	add(first, 0)
	check("open", 2, 1, 1)
	add(second, 1)
	row := check("open", 3, 2, 2)
	if len(row.ReasonCodes) != 1 || row.ReasonCodes[0] != "V101" {
		t.Fatalf("reason codes = %v", row.ReasonCodes)
	}

	page, err := h.q.ListModerationReports(h.ctx, sqlc.ListModerationReportsParams{
		CaseID: row.CaseID, PageLimit: 1,
	})
	if err != nil || len(page) != 1 {
		t.Fatalf("first page = %d, %v", len(page), err)
	}
	next, err := h.q.ListModerationReports(h.ctx, sqlc.ListModerationReportsParams{
		CaseID: row.CaseID, PageLimit: 10, AfterCreatedAt: page[0].CreatedAt,
		AfterReportID: page[0].ReportID,
	})
	if err != nil || len(next) != 1 || next[0].ReportID == page[0].ReportID {
		t.Fatalf("second page = %+v, %v", next, err)
	}
	counts, err := h.q.CountOpenModerationCases(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var users int64
	for _, count := range counts {
		if count.TargetType == "hub_user" {
			users = count.Cases
		}
	}
	if users < 1 {
		t.Fatalf("open counts = %+v", counts)
	}

	if _, err := h.tx.Exec(h.ctx, `UPDATE vetchium.moderation_reports
        SET state = 'dismissed' WHERE case_id = $1`, row.CaseID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.tx.Exec(h.ctx, `UPDATE vetchium.moderation_cases
        SET state = 'closed', open_reports = 0 WHERE case_id = $1`,
		row.CaseID); err != nil {
		t.Fatal(err)
	}
	add(first, 1)
	check("open", 4, 1, 3)

	decisions, err := h.q.ListModerationDecisions(h.ctx, row.CaseID)
	if err != nil || len(decisions) != 0 {
		t.Fatalf("decisions = %v, %v", decisions, err)
	}
}

func TestModerationReportsRaceIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool := shardtest.OwnerPool(t, databaseURL)
	one, other := newTestUUIDv7(t), newTestUUIDv7(t)
	for name, test := range map[string]struct {
		second  pgtype.UUID
		reports int32
	}{
		"two reporters": {other, 2},
		"one reporter":  {one, 1},
	} {
		t.Run(name, func(t *testing.T) {
			target := newModerationTarget(t)
			t.Cleanup(func() {
				_, _ = pool.Exec(ctx, `DELETE FROM vetchium.moderation_cases
                    WHERE target_key = $1`, target.key)
			})
			send := func(reporter pgtype.UUID) func(*sqlc.Queries) error {
				return func(q *sqlc.Queries) error {
					_, _, err := report(t, q, target, reporter)
					return err
				}
			}
			// raceWrites commits the first transaction but not its second one,
			// so the second report runs in a transaction of its own.
			commit := func(*sqlc.Queries) error {
				return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
					return send(test.second)(sqlc.New(tx))
				})
			}
			if err := raceWrites(t, ctx, pool, send(one), commit); err != nil {
				t.Fatal(err)
			}
			var cases, open, reports int32
			if err := pool.QueryRow(ctx, `SELECT count(*), max(open_reports),
                    (SELECT count(*) FROM vetchium.moderation_reports AS r
                     JOIN vetchium.moderation_cases AS c USING (case_id)
                     WHERE c.target_key = $1)
                FROM vetchium.moderation_cases WHERE target_key = $1`,
				target.key).Scan(&cases, &open, &reports); err != nil {
				t.Fatal(err)
			}
			if cases != 1 || open != test.reports || reports != test.reports {
				t.Fatalf("cases %d, open %d, reports %d, want 1, %d, %d",
					cases, open, reports, test.reports, test.reports)
			}
		})
	}
}

func TestHubSentReportCapIntegration(t *testing.T) {
	h := newBlocksHarness(t)
	user := h.user("reporter")
	insert := func(limit, want int64) {
		t.Helper()
		got, err := h.q.InsertHubSentReport(h.ctx, sqlc.InsertHubSentReportParams{
			SentReportID: newTestUUIDv7(t), HubUserDid: user, CapLimit: limit,
			Since: pgtype.Timestamptz{
				Time: time.Now().Add(-24 * time.Hour), Valid: true,
			},
		})
		if err != nil || got != want {
			t.Fatalf("insert under cap %d = %d, %v, want %d", limit, got, err, want)
		}
	}
	insert(2, 1)
	insert(2, 1)
	insert(2, 0)
	if _, err := h.tx.Exec(h.ctx, `UPDATE vetchium.hub_sent_reports
        SET created_at = now() - interval '25 hours' WHERE hub_user_did = $1`,
		user); err != nil {
		t.Fatal(err)
	}
	insert(2, 1)
}

func TestModerationWritesNameTheirCountryShardIntegration(t *testing.T) {
	tx := guardTx(t, shardAppConn(t), `SELECT vetchium.use_country_shard(101)`)
	refuses(t, tx, "a case of another number", statement(
		`INSERT INTO vetchium.moderation_cases (
            case_id, target_type, target_key, owner_did, country_shard_id
        ) VALUES (uuidv7(), 'org', 'guard', uuidv7(), 102)`))
}

func TestModerationSchemaConstraintsIntegration(t *testing.T) {
	h := newBlocksHarness(t)
	user := h.user("constraints")
	org, orgUser := newTestUUIDv7(t), newTestUUIDv7(t)
	caseID, decisionID := newTestUUIDv7(t), newTestUUIDv7(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.tx.Exec(h.ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`INSERT INTO vetchium.orgs (org_did, display_name, country,
        default_language, org_state, org_plan_oid)
        VALUES ($1, 'Moderated', 'DE', 'de-DE', 'active', 'org-free-tier')`, org)
	exec(`INSERT INTO vetchium.org_users (org_user_id, org_did, email_address,
        org_user_state, preferred_language)
        VALUES ($1, $2, 'owner@moderated.example', 'active', 'de-DE')`,
		orgUser, org)
	exec(`INSERT INTO vetchium.org_openings (org_opening_id, org_did,
        opening_number, opening_state, created_by, first_published_at,
        expires_at)
        VALUES ($1, $2, 1, 'published', $3, now(),
            now() + interval '180 days')`, newTestUUIDv7(t), org, orgUser)
	exec(`INSERT INTO vetchium.org_openings (org_opening_id, org_did,
        opening_number, created_by) VALUES ($1, $2, 2, $3)`,
		newTestUUIDv7(t), org, orgUser)
	exec(`INSERT INTO vetchium.moderation_cases (case_id, target_type,
        target_key, owner_did) VALUES ($1, 'post', 'constraints', $2)`,
		caseID, user)
	exec(`INSERT INTO vetchium.moderation_decisions (decision_id, case_id,
        action, reason_code, decided_by_admin_user_id, decided_by_email)
        VALUES ($1, $2, 'hide', 'V101', uuidv7(), 'a@example.com')`,
		decisionID, caseID)

	// An administrator's suspension stands with or without an earlier one.
	exec(`UPDATE vetchium.orgs SET org_state = 'admin_suspended'
        WHERE org_did = $1`, org)
	exec(`UPDATE vetchium.orgs SET suspended_at = now() WHERE org_did = $1`, org)
	// Hidden words stay.
	exec(`INSERT INTO vetchium.hub_posts (post_id, author_hub_user_did, kind,
        body, state) VALUES (repeat('a', 40), $1, 'post', 'words', 'hidden')`,
		user)

	caseColumns := `INSERT INTO vetchium.moderation_cases (case_id, target_type,
        target_key, owner_did, status, state, version, open_reports,
        total_reports, current_decision_id) VALUES `
	reportColumns := `INSERT INTO vetchium.moderation_reports (report_id,
        case_id, reporter_hub_user_did, reporter_handle,
        reporter_country_shard_id, reason_code, note, state) VALUES `
	decisionColumns := `INSERT INTO vetchium.moderation_decisions (decision_id,
        case_id, action, reason_code, author_text, internal_note, notify,
        decided_by_admin_user_id, decided_by_email) VALUES `
	suspendedColumns := `INSERT INTO vetchium.hub_suspended_accounts
        (hub_user_did, handle, account_country_shard_id, suspended, version)
        VALUES `
	id := "'" + dbvalue.FormatUUID(caseID) + "'"
	newCase := func(values string) string {
		return caseColumns + "(uuidv7(), " + values + ")"
	}
	newReport := func(values string) string {
		return reportColumns + "(uuidv7(), " + id + ", uuidv7(), " + values + ")"
	}
	newDecision := func(values string) string {
		return decisionColumns + "(uuidv7(), " + id + ", " + values +
			", uuidv7(), 'a@example.com')"
	}
	long := func(n int) string { return "'" + strings.Repeat("a", n) + "'" }

	for name, statement := range map[string]string{
		"case ID is a UUIDv7": caseColumns + `(gen_random_uuid(), 'post', 'k1',
            uuidv7(), 'visible', 'closed', 1, 0, 0, NULL)`,
		"target type": newCase(`'message', 'k2', uuidv7(), 'visible', 'closed',
            1, 0, 0, NULL`),
		"target key": newCase(`'post', '', uuidv7(), 'visible', 'closed', 1, 0,
            0, NULL`),
		"status value": newCase(`'post', 'k3', uuidv7(), 'gone', 'closed', 1,
            0, 0, uuidv7()`),
		"content is never suspended": newCase(`'post', 'k4', uuidv7(),
            'suspended', 'closed', 1, 0, 0, uuidv7()`),
		"an account is never hidden": newCase(`'org', 'k5', uuidv7(), 'hidden',
            'closed', 1, 0, 0, uuidv7()`),
		"state value": newCase(`'post', 'k6', uuidv7(), 'visible', 'done', 1,
            0, 0, NULL`),
		"version": newCase(`'post', 'k7', uuidv7(), 'visible', 'closed', 0, 0,
            0, NULL`),
		"open reports": newCase(`'post', 'k8', uuidv7(), 'visible', 'closed',
            1, -1, 0, NULL`),
		"open needs an open report": newCase(`'post', 'k9', uuidv7(),
            'visible', 'open', 1, 0, 0, NULL`),
		"total holds the open": newCase(`'post', 'k10', uuidv7(), 'visible',
            'open', 1, 2, 1, NULL`),
		"a status needs its decision": newCase(`'post', 'k11', uuidv7(),
            'hidden', 'closed', 1, 0, 0, NULL`),

		"reporter handle":    newReport(`'', 101, 'V101', NULL, 'open'`),
		"reporter number":    newReport(`'h', 0, 'V101', NULL, 'open'`),
		"report reason form": newReport(`'h', 101, 'spam', NULL, 'open'`),
		"empty note":         newReport(`'h', 101, 'V101', '', 'open'`),
		"untrimmed note":     newReport(`'h', 101, 'V101', ' a', 'open'`),
		"long note":          newReport(`'h', 101, 'V101', ` + long(1001) + `, 'open'`),
		"report state":       newReport(`'h', 101, 'V101', NULL, 'closed'`),

		"decision ID is a UUIDv7": decisionColumns + `(gen_random_uuid(), ` +
			id + `, 'restore', NULL, NULL, NULL, false, uuidv7(), 'a@b.c')`,
		"action": newDecision(`'approve', NULL, NULL, NULL, false`),
		"decision reason form": newDecision(
			`'hide', 'spam', NULL, NULL, false`),
		"hide needs a reason": newDecision(`'hide', NULL, NULL, NULL, false`),
		"restore has no reason": newDecision(
			`'restore', 'V101', NULL, NULL, false`),
		"restore has no author text": newDecision(
			`'restore', NULL, 'text', NULL, false`),
		"long author text": newDecision(
			`'hide', 'V101', ` + long(1001) + `, NULL, false`),
		"long internal note": newDecision(
			`'hide', 'V101', NULL, ` + long(2001) + `, false`),
		"a dismissal notifies nobody": newDecision(
			`'dismiss_reports', NULL, NULL, NULL, true`),
		"decider email": decisionColumns + `(uuidv7(), ` + id +
			`, 'restore', NULL, NULL, NULL, false, uuidv7(), '')`,

		"suspended handle":  suspendedColumns + `(uuidv7(), '', 101, true, 1)`,
		"suspended number":  suspendedColumns + `(uuidv7(), 'h', 0, true, 1)`,
		"suspended version": suspendedColumns + `(uuidv7(), 'h', 101, true, 0)`,

		"deleted needs hidden": `UPDATE vetchium.org_openings
            SET moderation_deleted_at = now() WHERE opening_number = 1`,
		"a draft is never hidden": `UPDATE vetchium.org_openings
            SET moderation_hidden_at = now() WHERE opening_number = 2`,
		"a domain suspension has its time": `UPDATE vetchium.orgs
            SET org_state = 'suspended', suspended_at = NULL`,
		"a hidden post keeps its words": `UPDATE vetchium.hub_posts
            SET body = NULL WHERE state = 'hidden'`,
		"a hidden reply keeps its words": `INSERT INTO vetchium.hub_reply_texts
            (reply_id, author_hub_user_did, post_owner_hub_user_did,
             post_owner_handle, post_owner_country_shard_id, post_id, state)
            VALUES (repeat('b', 40), '` + dbvalue.FormatUUID(user) + `',
                uuidv7(), 'o', 101, repeat('a', 40), 'hidden')`,
	} {
		t.Run(name, func(t *testing.T) {
			nested, err := h.tx.Begin(h.ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = nested.Rollback(h.ctx) }()
			_, err = nested.Exec(h.ctx, statement)
			var failure *pgconn.PgError
			if !errors.As(err, &failure) || failure.Code != "23514" {
				t.Fatalf("err = %v, want a check violation", err)
			}
		})
	}
}
