package hubapply

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"backend/internal/shardtest"

	"backend/internal/directoryclient"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/hub/profile"
	"github.com/vetchium/src/typespec/orgs/applications"
	"github.com/vetchium/src/typespec/orgs/openings"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
)

// integrationPools returns the owner pool for fixtures and cleanup, and a
// pool acting as the application role so the audit_required trigger applies
// to everything the handler commits.
func integrationPools(t testing.TB) (*pgxpool.Pool, *pgxpool.Pool) {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx := context.Background()
	owner := shardtest.OwnerPool(t, databaseURL)
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE vetchium_app")
		return err
	}
	// Enough for the benchmark's most parallel applicants.
	config.MaxConns = 32
	app, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	return owner, app
}

func newDID(t testing.TB) pgtype.UUID {
	t.Helper()
	did, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return did
}

type fixture struct {
	owner     *pgxpool.Pool
	executor  *commands.Executor
	orgDID    pgtype.UUID
	elsewhere pgtype.UUID
}

// newFixture seeds an active Org with opening 1 published, and removes the
// Org, its audit events, and the command results afterwards.
func newFixture(t testing.TB) *fixture {
	t.Helper()
	return newFixtureIn(t, shardtest.Number)
}

// newFixtureIn is newFixture for an Org of the country_shard number.
func newFixtureIn(t testing.TB, number int32) *fixture {
	t.Helper()
	_, app := integrationPools(t)
	config, err := pgxpool.ParseConfig(os.Getenv("TENANT_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	shardtest.Name(config, number)
	ctx := context.Background()
	owner, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	orgDID := newDID(t)
	userID := newDID(t)
	openingID := newDID(t)
	text := dbvalue.FormatUUID(orgDID)
	statements := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO vetchium.orgs (org_did, display_name, country,
            default_language, org_state, org_plan_oid)
            VALUES ($1, 'Apply Test', 'DE', 'de-DE', 'active', 'org-free-tier')`,
			[]any{orgDID}},
		{`INSERT INTO vetchium.org_users (org_user_id, org_did, email_address,
            org_user_state, preferred_language)
            VALUES ($1, $2, 'owner@apply.example', 'active', 'de-DE')`,
			[]any{userID, orgDID}},
		// now() is the statement time, so the expiry is exactly 180 days after
		// the first publication, as the table requires.
		{`INSERT INTO vetchium.org_domains (org_did, domain,
            verification_token, last_verified_at, last_conclusive_at,
            next_check_at)
            VALUES ($1, $2, 'abcdefghijklmnopqrstuvwxyz', now(), now(),
                now() + interval '1 day')`,
			[]any{orgDID, "apply-" + text[len(text)-12:] + ".example"}},
		{`INSERT INTO vetchium.org_openings (org_opening_id, org_did,
            opening_number, opening_state, created_by, first_published_at,
            expires_at)
            VALUES ($1, $2, 1, 'published', $3, now(),
                now() + interval '180 days')`,
			[]any{openingID, orgDID, userID}},
		{`INSERT INTO vetchium.org_opening_contents (org_opening_id, slot,
            title, description, language, employing_country,
            work_arrangement, employment_type, positions, updated_by)
            VALUES ($1, 'live', 'Engineer', 'Build things', 'en', 'DE',
                'on_site', 'full_time', 1, $2)`,
			[]any{openingID, userID}},
	}
	for _, statement := range statements {
		if _, err := owner.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.federation_command_ledger
            WHERE aggregate_id LIKE $1`, text+"%")
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.federation_outbox
            WHERE aggregate_id LIKE $1`, text+"%")
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE subject_org_did = $1 OR entity_id LIKE $2`, orgDID, text+"%")
		_, _ = owner.Exec(ctx, `DELETE FROM vetchium.orgs WHERE org_did = $1`,
			orgDID)
	})
	registry := commands.NewRegistry()
	Register(registry)
	f := &fixture{owner: owner, orgDID: orgDID, elsewhere: newDID(t)}
	// The Org's tenant is usa1 and every command comes from sgp, which the
	// directory says homes every applicant but f.elsewhere.
	f.executor = commands.NewExecutor(commands.ExecutorConfig{
		Pool: app, TenantID: "usa1", Registry: registry, Directory: f,
		Shards: shardtest.Receiving("usa1"),
	})
	return f
}

func (f *fixture) ResolvePrincipal(
	_ context.Context, request directoryspec.ResolvePrincipalRequest,
) (directoryclient.PrincipalRoute, *problem.Details, error) {
	home, number := directoryspec.TenantID("sgp"), shardtest.Sender
	if string(request.PrincipalDID) == dbvalue.FormatUUID(f.elsewhere) {
		home, number = "deu", shardtest.Elsewhere
	}
	return directoryclient.PrincipalRoute{
		ResolvePrincipalResponse: directoryspec.ResolvePrincipalResponse{
			PrincipalType:  request.PrincipalType,
			PrincipalDID:   request.PrincipalDID,
			CountryShardID: directoryspec.CountryShardID(number),
		},
		HomeTenantID: home,
	}, nil, nil
}

func (f *fixture) scalar(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var value int
	if err := f.owner.QueryRow(context.Background(), sql, args...).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func snapshot() profile.ApplicantSnapshot {
	return profile.ApplicantSnapshot{
		DisplayName: "Ada Lovelace", Handle: "abcd1234-0123456789a",
		ResidentCountry: "GB",
	}
}

// apply sends hub-apply for applicant to opening and returns the response.
func (f *fixture) apply(
	t *testing.T, commandID pgtype.UUID, applicant pgtype.UUID, opening int32,
	mutate func(*federationspec.HubApplyPayload),
) commands.Response {
	t.Helper()
	payload := federationspec.HubApplyPayload{
		OpeningNumber: openings.OpeningNumber(opening),
		ApplicantDID:  ptrDID(applicant), Snapshot: snapshot(),
	}
	if mutate != nil {
		mutate(&payload)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return f.send(t, commandID, f.orgDID, fmt.Sprint(opening), body)
}

func (f *fixture) send(
	t *testing.T, commandID, org pgtype.UUID, aggregate string, body []byte,
) commands.Response {
	t.Helper()
	response, err := f.executor.Execute(context.Background(), commands.Command{
		CommandID: commandID, CorrelationID: commandID, SourceTenantID: "sgp",
		InitiatorCountryShardID: shardtest.Sender,
		AuthorityCountryShardID: shardtest.Number,
		Kind:                    federationspec.HubApplyKind,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalOrg, DID: org,
		},
		AggregateID: dbvalue.FormatUUID(f.orgDID) + ":" + aggregate,
		Payload:     body,
	})
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func problemType(t *testing.T, response commands.Response) string {
	t.Helper()
	var body struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(response.Body, &body); err != nil {
		t.Fatal(err)
	}
	return body.Type
}

func TestHubApplyCreatesAnApplicationIntegration(t *testing.T) {
	f := newFixture(t)
	first, second := newDID(t), newDID(t)
	note := applications.ApplicationCoverNote("I would love to join")
	response := f.apply(t, newDID(t), first, 1, func(p *federationspec.HubApplyPayload) {
		p.CoverNote = &note
	})
	var result federationspec.HubApplyResult
	if response.Status != 201 || json.Unmarshal(response.Body, &result) != nil ||
		result.ApplicationNumber != 1 || result.OpeningNumber != 1 {
		t.Fatalf("first application = %d %s", response.Status, response.Body)
	}
	response = f.apply(t, newDID(t), second, 1, nil)
	if response.Status != 201 || json.Unmarshal(response.Body, &result) != nil ||
		result.ApplicationNumber != 2 {
		t.Fatalf("second application = %d %s", response.Status, response.Body)
	}
	if got := f.scalar(t, `SELECT next_application_number
        FROM vetchium.org_openings WHERE org_did = $1`, f.orgDID); got != 3 {
		t.Fatalf("next application number = %d, want 3", got)
	}
	if got := f.scalar(t, `SELECT count(*) FROM vetchium.org_applicants
        WHERE org_did = $1 AND applicant_kind = 'hub_user'`, f.orgDID); got != 2 {
		t.Fatalf("applicants = %d, want 2", got)
	}
	var state, stored, coverNote string
	if err := f.owner.QueryRow(context.Background(), `SELECT a.application_state::text,
        a.snapshot ->> 'display_name', COALESCE(a.cover_note, '')
        FROM vetchium.org_applications AS a
        JOIN vetchium.org_openings AS o USING (org_opening_id)
        WHERE o.org_did = $1 AND a.application_number = 1`, f.orgDID).
		Scan(&state, &stored, &coverNote); err != nil {
		t.Fatal(err)
	}
	if state != "submitted" || stored != "Ada Lovelace" || coverNote != string(note) {
		t.Fatalf("stored application = %q %q %q", state, stored, coverNote)
	}
	if got := f.scalar(t, `SELECT count(*) FROM vetchium.org_application_history AS h
        JOIN vetchium.org_applications AS a USING (org_application_id)
        JOIN vetchium.org_openings AS o USING (org_opening_id)
        WHERE o.org_did = $1 AND h.action = 'applied'
          AND h.actor_kind = 'applicant'`, f.orgDID); got != 2 {
		t.Fatalf("history entries = %d, want 2", got)
	}
	// Exactly one audit event per application, carrying no profile text.
	if got := f.scalar(t, `SELECT count(*) FROM vetchium.audit_events
        WHERE subject_org_did = $1 AND action = 'org.application.applied'
          AND actor_type = 'hub_user'
          AND payload::text NOT LIKE '%Lovelace%'
          AND payload::text NOT LIKE '%love to join%'`, f.orgDID); got != 2 {
		t.Fatalf("audit events = %d, want 2", got)
	}
}

func TestHubApplyReplaysTheStoredOutcomeIntegration(t *testing.T) {
	f := newFixture(t)
	applicant, commandID := newDID(t), newDID(t)
	first := f.apply(t, commandID, applicant, 1, nil)
	replay := f.apply(t, commandID, applicant, 1, nil)
	if first.Status != 201 || replay.Status != 201 ||
		string(first.Body) != string(replay.Body) {
		t.Fatalf("replay = %d %s, first = %d %s",
			replay.Status, replay.Body, first.Status, first.Body)
	}
	if got := f.scalar(t, `SELECT count(*) FROM vetchium.audit_events
        WHERE subject_org_did = $1 AND action = 'org.application.applied'`,
		f.orgDID); got != 1 {
		t.Fatalf("audit events = %d, want 1", got)
	}
}

func TestHubApplyToAHiddenOpeningIntegration(t *testing.T) {
	f := newFixture(t)
	if _, err := f.owner.Exec(context.Background(), `UPDATE
        vetchium.org_openings SET moderation_hidden_at = now()
        WHERE org_did = $1`, f.orgDID); err != nil {
		t.Fatal(err)
	}
	response := f.apply(t, newDID(t), newDID(t), 1, nil)
	if response.Status != 409 || problemType(t, response) !=
		"vetchium-problem-details/hub-opening-not-accepting" {
		t.Fatalf("apply = %d %s", response.Status, response.Body)
	}
}

func TestHubApplyRefusesASecondApplicationIntegration(t *testing.T) {
	f := newFixture(t)
	applicant := newDID(t)
	if response := f.apply(t, newDID(t), applicant, 1, nil); response.Status != 201 {
		t.Fatalf("first application = %d %s", response.Status, response.Body)
	}
	response := f.apply(t, newDID(t), applicant, 1, nil)
	if response.Status != 409 ||
		problemType(t, response) != "vetchium-problem-details/hub-application-exists" {
		t.Fatalf("duplicate = %d %s", response.Status, response.Body)
	}
	// A withdrawn application still counts: one per applicant ever.
	if _, err := f.owner.Exec(context.Background(), `UPDATE vetchium.org_applications
        SET application_state = 'withdrawn' WHERE org_opening_id IN (
            SELECT org_opening_id FROM vetchium.org_openings WHERE org_did = $1)`,
		f.orgDID); err != nil {
		t.Fatal(err)
	}
	response = f.apply(t, newDID(t), applicant, 1, nil)
	if response.Status != 409 ||
		problemType(t, response) != "vetchium-problem-details/hub-application-exists" {
		t.Fatalf("after withdrawal = %d %s", response.Status, response.Body)
	}
	if got := f.scalar(t, `SELECT next_application_number
        FROM vetchium.org_openings WHERE org_did = $1`, f.orgDID); got != 2 {
		t.Fatalf("a refusal consumed a number: next = %d", got)
	}
	if got := f.scalar(t, `SELECT count(*) FROM vetchium.audit_events
        WHERE subject_org_did = $1 AND action = 'org.application.applied'`,
		f.orgDID); got != 1 {
		t.Fatalf("audit events = %d, want 1", got)
	}
}

func TestHubApplyConcurrentDuplicatesCreateOneApplicationIntegration(t *testing.T) {
	f := newFixture(t)
	applicant := newDID(t)
	const attempts = 8
	statuses := make([]int, attempts)
	var wait sync.WaitGroup
	for index := range attempts {
		wait.Add(1)
		go func() {
			defer wait.Done()
			statuses[index] = f.apply(t, newDID(t), applicant, 1, nil).Status
		}()
	}
	wait.Wait()
	created, refused := 0, 0
	for _, status := range statuses {
		switch status {
		case 201:
			created++
		case 409:
			refused++
		}
	}
	if created != 1 || refused != attempts-1 {
		t.Fatalf("statuses = %v, want one 201 and the rest 409", statuses)
	}
	if got := f.scalar(t, `SELECT count(*) FROM vetchium.org_applications AS a
        JOIN vetchium.org_openings AS o USING (org_opening_id)
        WHERE o.org_did = $1`, f.orgDID); got != 1 {
		t.Fatalf("applications = %d, want 1", got)
	}
}

func TestHubApplyConcurrentApplicantsGetDistinctNumbersIntegration(t *testing.T) {
	f := newFixture(t)
	const applicants = 8
	var wait sync.WaitGroup
	for range applicants {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if response := f.apply(t, newDID(t), newDID(t), 1, nil); response.Status != 201 {
				t.Errorf("application = %d %s", response.Status, response.Body)
			}
		}()
	}
	wait.Wait()
	if got := f.scalar(t, `SELECT count(DISTINCT a.application_number)
        FROM vetchium.org_applications AS a
        JOIN vetchium.org_openings AS o USING (org_opening_id)
        WHERE o.org_did = $1 AND a.application_number BETWEEN 1 AND $2`,
		f.orgDID, applicants); got != applicants {
		t.Fatalf("distinct numbers = %d, want %d", got, applicants)
	}
	if got := f.scalar(t, `SELECT next_application_number
        FROM vetchium.org_openings WHERE org_did = $1`, f.orgDID); got != applicants+1 {
		t.Fatalf("next application number = %d", got)
	}
}

func TestHubApplyRefusesAnOpeningThatIsNotAcceptingIntegration(t *testing.T) {
	for _, change := range []struct {
		name string
		sql  string
	}{
		{"paused", `UPDATE vetchium.org_openings SET opening_state = 'paused'
            WHERE org_did = $1`},
		{"closed", `UPDATE vetchium.org_openings SET opening_state = 'closed',
            ended_at = now() WHERE org_did = $1`},
		{"suspended Org", `UPDATE vetchium.orgs SET org_state = 'suspended',
            suspended_at = now() WHERE org_did = $1`},
	} {
		t.Run(change.name, func(t *testing.T) {
			f := newFixture(t)
			if _, err := f.owner.Exec(context.Background(), change.sql, f.orgDID); err != nil {
				t.Fatal(err)
			}
			response := f.apply(t, newDID(t), newDID(t), 1, nil)
			if response.Status != 409 || problemType(t, response) !=
				"vetchium-problem-details/hub-opening-not-accepting" {
				t.Fatalf("response = %d %s", response.Status, response.Body)
			}
			if got := f.scalar(t, `SELECT count(*) FROM vetchium.org_applicants
                WHERE org_did = $1`, f.orgDID); got != 0 {
				t.Fatalf("a refusal left %d applicants", got)
			}
		})
	}
}

func TestHubApplyRefusesAnUnknownOpeningIntegration(t *testing.T) {
	f := newFixture(t)
	response := f.apply(t, newDID(t), newDID(t), 99, nil)
	if response.Status != 404 || problemType(t, response) !=
		"vetchium-problem-details/hub-opening-not-found" {
		t.Fatalf("response = %d %s", response.Status, response.Body)
	}
}

func TestHubApplyRejectsAMalformedPayloadIntegration(t *testing.T) {
	f := newFixture(t)
	cases := map[string][]byte{
		"unknown field":    []byte(`{"opening_number":1,"surprise":true}`),
		"invalid snapshot": []byte(`{"opening_number":1,"applicant_did":"x","snapshot":{}}`),
		"not an object":    []byte(`[]`),
	}
	for name, body := range cases {
		response := f.send(t, newDID(t), f.orgDID, "1", body)
		if response.Status != 400 || problemType(t, response) !=
			"vetchium-problem-details/validation-failed" {
			t.Errorf("%s: response = %d %s", name, response.Status, response.Body)
		}
	}
	if got := f.scalar(t, `SELECT count(*) FROM vetchium.org_applicants
        WHERE org_did = $1`, f.orgDID); got != 0 {
		t.Fatalf("a rejection left %d applicants", got)
	}
}

func TestHubApplyForAnUnknownOrgIsMisdirectedIntegration(t *testing.T) {
	f := newFixture(t)
	body, err := json.Marshal(federationspec.HubApplyPayload{
		OpeningNumber: 1, ApplicantDID: ptrDID(newDID(t)), Snapshot: snapshot(),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.executor.Execute(context.Background(), commands.Command{
		CommandID: newDID(t), CorrelationID: newDID(t), SourceTenantID: "sgp",
		InitiatorCountryShardID: shardtest.Sender,
		AuthorityCountryShardID: shardtest.Number,
		Kind:                    federationspec.HubApplyKind,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalOrg, DID: newDID(t),
		},
		AggregateID: "1", Payload: body,
	})
	if err != commands.ErrMisdirected {
		t.Fatalf("err = %v, want ErrMisdirected", err)
	}
}

func ptrDID(did pgtype.UUID) hub.HubUserDID {
	return hub.HubUserDID(dbvalue.FormatUUID(did))
}

func TestHubApplyEnqueuesTheApplicantsProjectionIntegration(t *testing.T) {
	f := newFixture(t)
	applicant := newDID(t)
	if response := f.apply(t, newDID(t), applicant, 1, nil); response.Status != 201 {
		t.Fatalf("application = %d %s", response.Status, response.Body)
	}
	var kind, aggregateType, aggregateID string
	var version int
	var payload []byte
	if err := f.owner.QueryRow(context.Background(), `SELECT kind,
        aggregate_type, aggregate_id, aggregate_version, payload_bytes
        FROM vetchium.federation_outbox
        WHERE destination_principal_type = 'hub_user'
          AND destination_principal_did = $1`, applicant).
		Scan(&kind, &aggregateType, &aggregateID, &version, &payload); err != nil {
		t.Fatal(err)
	}
	if kind != "hub-application-changed" || aggregateType != "org_application" ||
		aggregateID != dbvalue.FormatUUID(f.orgDID)+":1:1" || version != 1 {
		t.Fatalf("event = %s %s %s v%d", kind, aggregateType, aggregateID, version)
	}
	var projected federationspec.HubApplicationChangedPayload
	if err := json.Unmarshal(payload, &projected); err != nil ||
		len(projected.Validate()) != 0 || projected.Status != "applied" ||
		projected.OpeningTitle != "Engineer" ||
		projected.OrgDisplayName != "Apply Test" ||
		len(projected.PendingActions) != 0 {
		t.Fatalf("payload = %s (%v)", payload, err)
	}
	for _, private := range []string{"Lovelace", "snapshot", "stage", "owner@"} {
		if strings.Contains(string(payload), private) {
			t.Fatalf("payload carries %q: %s", private, payload)
		}
	}
}

func TestHubApplyRefusesAnApplicantHomedElsewhereIntegration(t *testing.T) {
	f := newFixture(t)
	response := f.apply(t, newDID(t), f.elsewhere, 1, nil)
	if response.Status != 403 || problemType(t, response) !=
		"vetchium-problem-details/federation-initiator-mismatch" {
		t.Fatalf("response = %d %s", response.Status, response.Body)
	}
	if got := f.scalar(t, `SELECT count(*) FROM vetchium.org_applicants
        WHERE org_did = $1`, f.orgDID); got != 0 {
		t.Fatalf("a refusal left %d applicants", got)
	}
}

func TestHubApplyStoresAnswersOrRejectsThemIntegration(t *testing.T) {
	f := newFixture(t)
	required, optional := questionID(0), questionID(1)
	if _, err := f.owner.Exec(context.Background(), `UPDATE vetchium.org_opening_contents AS c
        SET questions = $2::jsonb
        FROM vetchium.org_openings AS o
        WHERE o.org_opening_id = c.org_opening_id AND o.org_did = $1`, f.orgDID,
		`[{"id":"`+string(required)+`","text":"Permit?","type":"yes_no","required":true},`+
			`{"id":"`+string(optional)+`","text":"Why?","type":"long_text","required":false}]`); err != nil {
		t.Fatal(err)
	}
	applicant, commandID := newDID(t), newDID(t)
	onlyOptional := func(p *federationspec.HubApplyPayload) {
		p.Answers = []applications.ApplicationAnswer{
			{QuestionID: optional, Value: applications.TextAnswer("Because")},
		}
	}
	refused := f.apply(t, commandID, applicant, 1, onlyOptional)
	var body struct {
		Type        string                         `json:"type"`
		QuestionIDs []common.ApplicationQuestionID `json:"question_ids"`
	}
	if refused.Status != 422 || json.Unmarshal(refused.Body, &body) != nil ||
		body.Type != "vetchium-problem-details/hub-application-answers-invalid" ||
		len(body.QuestionIDs) != 1 || body.QuestionIDs[0] != required {
		t.Fatalf("refusal = %d %s", refused.Status, refused.Body)
	}
	// The rejection is the command's stored outcome, replayed as is.
	if replay := f.apply(t, commandID, applicant, 1, onlyOptional); replay.Status != 422 ||
		string(replay.Body) != string(refused.Body) {
		t.Fatalf("replay = %d %s", replay.Status, replay.Body)
	}
	if got := f.scalar(t, `SELECT count(*) FROM vetchium.org_applications AS a
        JOIN vetchium.org_openings AS o USING (org_opening_id)
        WHERE o.org_did = $1`, f.orgDID); got != 0 {
		t.Fatalf("applications after refusal = %d", got)
	}
	created := f.apply(t, newDID(t), applicant, 1, func(p *federationspec.HubApplyPayload) {
		p.Answers = []applications.ApplicationAnswer{
			{QuestionID: required, Value: applications.BooleanAnswer(true)},
			{QuestionID: optional, Value: applications.TextAnswer("   ")},
		}
	})
	if created.Status != 201 {
		t.Fatalf("application = %d %s", created.Status, created.Body)
	}
	var stored []applications.AnsweredQuestion
	var encoded []byte
	if err := f.owner.QueryRow(context.Background(), `SELECT a.answers
        FROM vetchium.org_applications AS a
        JOIN vetchium.org_openings AS o USING (org_opening_id)
        WHERE o.org_did = $1`, f.orgDID).Scan(&encoded); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &stored); err != nil || len(stored) != 2 ||
		*stored[0].ID != required || stored[0].Answer == nil || !*stored[0].Answer.Boolean ||
		*stored[1].ID != optional || stored[1].Text != "Why?" || stored[1].Answer != nil {
		t.Fatalf("stored answers = %s", encoded)
	}
	// History and audit hold no answers (HP-QST-005).
	if got := f.scalar(t, `SELECT count(*) FROM vetchium.audit_events
        WHERE subject_org_did = $1 AND payload::text LIKE '%Permit%'`, f.orgDID); got != 0 {
		t.Fatalf("audit events with answers = %d", got)
	}
}
