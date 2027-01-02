package hubreports

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	hubmoderation "github.com/vetchium/src/typespec/hub/moderation"
	"github.com/vetchium/src/typespec/hub/openings"
	hubposts "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/hub/profile"
	"github.com/vetchium/src/typespec/orgs"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/federation/commands/commandtest"
	"backend/internal/moderation/moderationtest"
	"backend/internal/postid"
	"backend/internal/shardtest"
)

const number = commandtest.Authority

type authorityFixture struct {
	t        *testing.T
	owner    *pgxpool.Pool
	executor *commands.Executor
	seeded   *moderationtest.Seeder
}

func newAuthorityFixture(t *testing.T) *authorityFixture {
	t.Helper()
	owner, app := commandtest.Pools(t)
	registry := commands.NewRegistry()
	Register(registry)
	return &authorityFixture{
		t: t, owner: owner,
		executor: commands.NewExecutor(commands.ExecutorConfig{
			Pool: app, TenantID: "sgp", Registry: registry,
			Shards: shardtest.All("sgp"),
		}),
		seeded: moderationtest.New(t, owner, number),
	}
}

type outcome struct {
	status int
	body   string
}

// reporter seeds a Hub user of another number and removes the ledger rows of
// their reports after the test.
func (f *authorityFixture) reporter() pgtype.UUID {
	f.t.Helper()
	did, _ := commandtest.SeedHubUser(f.t, f.owner, commandtest.Initiator)
	f.t.Cleanup(func() {
		_, _ = f.owner.Exec(context.Background(),
			`DELETE FROM vetchium.federation_command_ledger
            WHERE aggregate_id = $1`, dbvalue.FormatUUID(did))
	})
	return did
}

// report runs the command at this tenant as its authority.
func (f *authorityFixture) report(
	authority commands.Principal, reporter pgtype.UUID,
	target hubmoderation.ReportTarget, note string,
) outcome {
	f.t.Helper()
	reporterID := dbvalue.FormatUUID(reporter)
	payload := federationspec.HubReportSubmitPayload{
		Target: target, ReasonCode: common.ReasonSpam,
		ReporterHubUserDID: hub.HubUserDID(reporterID),
		ReporterHandle:     "reporter-0123456789a",
	}
	if note != "" {
		value := common.ModerationReportNote(note)
		payload.Note = &value
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatal(err)
	}
	response, err := f.executor.Execute(context.Background(), commands.Command{
		CommandID: commandtest.NewID(f.t), CorrelationID: commandtest.NewID(f.t),
		SourceTenantID: "sgp",
		Kind:           federationspec.HubReportSubmitKind, AggregateID: reporterID,
		Authority: authority, Payload: encoded,
		InitiatorCountryShardID: commandtest.Initiator,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return outcome{status: response.Status, body: string(response.Body)}
}

func user(did pgtype.UUID) commands.Principal {
	return commands.Principal{Type: directoryspec.PrincipalHubUser, DID: did}
}

func org(did pgtype.UUID) commands.Principal {
	return commands.Principal{Type: directoryspec.PrincipalOrg, DID: did}
}

func postTarget(
	kind common.ModerationTargetType, postID string,
) hubmoderation.ReportTarget {
	address := hubmoderation.ReportTarget{Type: kind}
	owner := profileAddress("someone-0123456789a")
	id := hubposts.PostID(postID)
	address.Owner, address.PostID = &owner, &id
	return address
}

func openingTarget(domain string, opening int) hubmoderation.ReportTarget {
	value := orgs.OrgDomain(domain)
	n := openings.OpeningNumber(opening)
	return hubmoderation.ReportTarget{
		Type: common.ModerationTargetOpening, Domain: &value, OpeningNumber: &n,
	}
}

func orgTarget(domain string) hubmoderation.ReportTarget {
	value := orgs.OrgDomain(domain)
	return hubmoderation.ReportTarget{
		Type: common.ModerationTargetOrg, Domain: &value,
	}
}

func userTarget() hubmoderation.ReportTarget {
	value := profileAddress("someone-0123456789a")
	return hubmoderation.ReportTarget{
		Type: common.ModerationTargetHubUser, Address: &value,
	}
}

func TestAuthorityStoresOneCasePerVisibleTargetIntegration(t *testing.T) {
	f := newAuthorityFixture(t)
	s := f.seeded
	author := s.HubUser()
	post := s.Post(author, "post", "live")
	article := s.Post(author, "article", "live")
	reply := s.Reply(author, post, "live")
	company := s.Org("active")
	s.Opening(company, 1, "published", false)
	s.Opening(company, 2, "closed", false)
	replyTarget := postTarget(common.ModerationTargetReply, post)
	replyID := hubposts.PostID(reply)
	replyTarget.ReplyID = &replyID

	for name, c := range map[string]struct {
		authority commands.Principal
		target    hubmoderation.ReportTarget
		key       string
	}{
		"post": {user(author), postTarget(common.ModerationTargetPost, post), post},
		"article": {user(author),
			postTarget(common.ModerationTargetArticle, article), article},
		"reply": {user(author), replyTarget, reply},
		"opening": {org(company.DID), openingTarget(company.Domain, 1),
			dbvalue.FormatUUID(company.DID) + ":1"},
		"closed opening": {org(company.DID), openingTarget(company.Domain, 2),
			dbvalue.FormatUUID(company.DID) + ":2"},
		"hub user": {user(author), userTarget(), dbvalue.FormatUUID(author)},
		"org": {org(company.DID), orgTarget(company.Domain),
			dbvalue.FormatUUID(company.DID)},
	} {
		t.Run(name, func(t *testing.T) {
			reporter := f.reporter()
			note := "a private note " + dbvalue.FormatUUID(reporter)
			if got := f.report(c.authority, reporter, c.target, note); got.status != 200 {
				t.Fatalf("report = %+v", got)
			}
			// A second report while the first is open adds nothing.
			if got := f.report(c.authority, reporter, c.target, note); got.status != 200 {
				t.Fatalf("second report = %+v", got)
			}
			var state, status, targetType string
			var open, total, shard int
			if err := f.owner.QueryRow(context.Background(), `
                SELECT state, status, target_type, open_reports, total_reports,
                    country_shard_id
                FROM vetchium.moderation_cases WHERE target_key = $1`, c.key).
				Scan(&state, &status, &targetType, &open, &total, &shard); err != nil {
				t.Fatal(err)
			}
			if state != "open" || status != "visible" ||
				targetType != string(c.target.Type) || open != 1 || total != 1 ||
				shard != int(number) {
				t.Fatalf("case = %s %s %s %d %d %d",
					state, status, targetType, open, total, shard)
			}
			var audits, leaked int
			if err := f.owner.QueryRow(context.Background(), `
                SELECT count(*) FILTER (WHERE action = 'moderation.report.added'),
                    count(*) FILTER (WHERE payload::text LIKE '%' || $2 || '%')
                FROM vetchium.audit_events AS a
                JOIN vetchium.moderation_cases AS c ON c.case_id::text = a.entity_id
                WHERE c.target_key = $1`, c.key, "private note").
				Scan(&audits, &leaked); err != nil {
				t.Fatal(err)
			}
			if audits != 1 || leaked != 0 {
				t.Fatalf("audits = %d, with the note = %d", audits, leaked)
			}
		})
	}
}

func TestAuthorityReopensAClosedCaseIntegration(t *testing.T) {
	f := newAuthorityFixture(t)
	author := f.seeded.HubUser()
	first := f.reporter()
	f.report(user(author), first, userTarget(), "")
	key := dbvalue.FormatUUID(author)
	for _, sql := range []string{
		`UPDATE vetchium.moderation_reports SET state = 'dismissed'
         WHERE case_id = (SELECT case_id FROM vetchium.moderation_cases
             WHERE target_key = $1)`,
		`UPDATE vetchium.moderation_cases SET state = 'closed', open_reports = 0
         WHERE target_key = $1`,
	} {
		if _, err := f.owner.Exec(context.Background(), sql, key); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.report(user(author), first, userTarget(), ""); got.status != 200 {
		t.Fatalf("report = %+v", got)
	}
	var state string
	var total int
	if err := f.owner.QueryRow(context.Background(), `
        SELECT state, total_reports FROM vetchium.moderation_cases
        WHERE target_key = $1`, key).Scan(&state, &total); err != nil {
		t.Fatal(err)
	}
	if state != "open" || total != 2 {
		t.Fatalf("case = %s, %d", state, total)
	}
}

func TestAuthorityRefusesWhatOthersCannotReadIntegration(t *testing.T) {
	f := newAuthorityFixture(t)
	s := f.seeded
	author, other := s.HubUser(), s.HubUser()
	disabled := s.HubUser()
	s.Exec(`UPDATE vetchium.hub_users SET hub_user_state = 'disabled'
        WHERE hub_user_did = $1`, disabled)
	live := s.Post(author, "post", "live")
	removed := s.Post(author, "post", "removed")
	hidden := s.Post(author, "post", "hidden")
	unpublished := s.Post(author, "article", "unpublished")
	liveArticle := s.Post(author, "article", "live")
	hiddenReply := s.Reply(author, live, "hidden")
	company, suspended := s.Org("active"), s.Org("suspended")
	s.Opening(company, 1, "published", true)
	s.Opening(company, 2, "draft", false)
	s.Opening(company, 3, "published", false)
	replyTarget := postTarget(common.ModerationTargetReply, live)
	hiddenID := hubposts.PostID(hiddenReply)
	replyTarget.ReplyID = &hiddenID
	missing, err := postid.New()
	if err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		authority commands.Principal
		target    hubmoderation.ReportTarget
	}{
		"missing post": {user(author),
			postTarget(common.ModerationTargetPost, missing)},
		"another owner's post": {user(other),
			postTarget(common.ModerationTargetPost, live)},
		"removed post": {user(author),
			postTarget(common.ModerationTargetPost, removed)},
		"hidden post": {user(author),
			postTarget(common.ModerationTargetPost, hidden)},
		"article as a post": {user(author),
			postTarget(common.ModerationTargetPost, liveArticle)},
		"unpublished article": {user(author),
			postTarget(common.ModerationTargetArticle, unpublished)},
		"hidden reply":   {user(author), replyTarget},
		"disabled user":  {user(disabled), userTarget()},
		"hidden opening": {org(company.DID), openingTarget(company.Domain, 1)},
		"draft opening":  {org(company.DID), openingTarget(company.Domain, 2)},
		"another domain": {org(company.DID), openingTarget(suspended.Domain, 3)},
		"suspended org":  {org(suspended.DID), orgTarget(suspended.Domain)},
	} {
		t.Run(name, func(t *testing.T) {
			got := f.report(c.authority, f.reporter(), c.target, "")
			if got.status != 404 ||
				!strings.Contains(got.body, "hub-report-target-not-found") {
				t.Fatalf("report = %+v", got)
			}
		})
	}
}

// Every row of the count has the reporter's number, and every row of the case
// the target's (CS-MSG-005).
func TestReportBetweenTwoNumbersIntegration(t *testing.T) {
	owner, app := commandtest.Pools(t)
	registry := commands.NewRegistry()
	Register(registry)
	seeder := moderationtest.New(t, owner, commandtest.Authority)
	seed := func(t *testing.T, visible bool) commandtest.Case {
		reporter, handle := commandtest.SeedHubUser(t, owner, commandtest.Initiator)
		author := seeder.HubUser()
		if !visible {
			seeder.Exec(`UPDATE vetchium.hub_users SET hub_user_state = 'disabled'
                WHERE hub_user_did = $1`, author)
		}
		id := dbvalue.FormatUUID(reporter)
		_, digest := commandtest.Key(t)
		key, _ := commandtest.Key(t)
		return commandtest.Case{
			Request: commands.Request{
				Kind:        federationspec.HubReportSubmitKind,
				Authority:   user(author),
				AggregateID: id,
				Owner: commands.Owner{
					Type: commands.OwnerHubUser, ID: id,
					CountryShardID: commandtest.Initiator,
				},
				IdempotencyKey: key, RequestDigest: digest,
				Payload: federationspec.HubReportSubmitPayload{
					Target: userTarget(), ReasonCode: common.ReasonSpam,
					ReporterHubUserDID: hub.HubUserDID(id),
					ReporterHandle:     hub.HubHandle(handle),
				},
				Prepare: Prepare(reporter, time.Now()),
			},
			HandlerRow: `SELECT r.xmin::text FROM vetchium.moderation_reports AS r
                WHERE r.reporter_hub_user_did = $1`,
			HandlerArgs: []any{reporter},
			HandlerTables: []string{
				"moderation_reports", "moderation_cases", "audit_events",
			},
		}
	}
	commandtest.Run(t, commandtest.Family{
		Owner: owner, App: app, Registry: registry,
		Success: func(t *testing.T) commandtest.Case { return seed(t, true) },
		Refusal: func(t *testing.T) commandtest.Case { return seed(t, false) },
	})
}

func TestReporterIsTheInitiator(t *testing.T) {
	did := "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	principal, ok := Reporter(commands.Command{
		Payload: json.RawMessage(`{"reporter_hub_user_did":"` + did + `"}`),
	})
	if !ok || principal.Type != directoryspec.PrincipalHubUser ||
		dbvalue.FormatUUID(principal.DID) != did {
		t.Fatalf("initiator = %+v, %v", principal, ok)
	}
	if _, ok := Reporter(commands.Command{
		Payload: json.RawMessage(`{}`),
	}); ok {
		t.Fatal("a payload without a reporter has an initiator")
	}
}

func profileAddress(value string) profile.ProfileAddress {
	return profile.ProfileAddress(value)
}
