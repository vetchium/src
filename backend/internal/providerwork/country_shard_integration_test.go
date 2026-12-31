package providerwork

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/orgs/applications"
	"github.com/vetchium/src/typespec/orgs/marketplace"
	workspec "github.com/vetchium/src/typespec/orgs/marketplace/work"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
	"backend/internal/federation/commands"
	"backend/internal/shardtest"
)

// Every row of a provider work command has the client's number.
func TestProviderWorkWritesTheClientsNumberIntegration(t *testing.T) {
	owner, app := pools(t)
	client, _ := seedOrg(t, owner)
	provider := newID(t)
	engagement := seedEngagement(t, owner, client, provider)
	_, work, interview := seedInterview(t, owner, client, provider, engagement)

	registry := commands.NewRegistry()
	Register(registry)
	text := dbvalue.FormatUUID(work)
	runCommand(t, app, registry, client, federationspec.WorkCancelInterviewKind, text,
		cancelInterview(engagement, work, provider, 1))
	shardtest.RequireWritten(t, owner, shardtest.Number,
		[]string{"org_applications", "org_interviews", "org_application_history",
			"audit_events", "federation_outbox"},
		`SELECT xmin::text FROM vetchium.org_interviews
        WHERE org_interview_id = $1`, interview)
}

func cancelInterview(
	engagement, work, provider pgtype.UUID, number int32,
) federationspec.WorkInterviewReferencePayload {
	return federationspec.WorkInterviewReferencePayload{
		WorkActor: federationspec.WorkActor{
			EngagementID:   marketplace.EngagementID(dbvalue.FormatUUID(engagement)),
			WorkID:         workspec.WorkID(dbvalue.FormatUUID(work)),
			ProviderOrgDID: orgs.OrgDID(dbvalue.FormatUUID(provider)),
			ActorEmail:     "panel@scouts.example",
		},
		InterviewNumber: applications.InterviewNumber(number),
	}
}

// seedInterview seeds a scheduled interview of one of client's applications
// that the engagement's provider performs, and returns the applicant, the id
// of the routed work, and the interview.
func seedInterview(
	t *testing.T, owner *pgxpool.Pool, client, provider, engagement pgtype.UUID,
) (pgtype.UUID, pgtype.UUID, pgtype.UUID) {
	t.Helper()
	user, opening, stage, applicant := newID(t), newID(t), newID(t), newID(t)
	application, assignment, work, interview := newID(t), newID(t), newID(t), newID(t)
	hubUser := newID(t)
	exec(t, owner, `INSERT INTO vetchium.org_users (org_user_id, org_did,
            email_address, org_user_state, preferred_language)
        VALUES ($1, $2, 'owner@client.example', 'active', 'de-DE')`, user, client)
	exec(t, owner, `INSERT INTO vetchium.org_openings (org_opening_id, org_did,
            opening_number, opening_state, created_by, first_published_at,
            expires_at)
        VALUES ($1, $2, 1, 'published', $3, now(), now() + interval '180 days')`,
		opening, client, user)
	exec(t, owner, `INSERT INTO vetchium.org_opening_contents (org_opening_id,
            slot, title, description, language, employing_country,
            work_arrangement, employment_type, positions, updated_by)
        VALUES ($1, 'live', 'Engineer', 'Build', 'en', 'DE', 'on_site',
            'full_time', 1, $2)`, opening, user)
	exec(t, owner, `INSERT INTO vetchium.org_opening_stages (
            org_opening_stage_id, org_opening_id, position, name, stage_kind)
        VALUES ($1, $2, 1, 'Panel', 'interview')`, stage, opening)
	exec(t, owner, `INSERT INTO vetchium.org_applicants (org_applicant_id,
            org_did, applicant_kind, hub_user_did)
        VALUES ($1, $2, 'hub_user', $3)`, applicant, client, hubUser)
	t.Cleanup(func() {
		_, _ = owner.Exec(context.Background(), `DELETE FROM vetchium.federation_outbox
            WHERE destination_principal_did = $1`, hubUser)
	})
	exec(t, owner, `INSERT INTO vetchium.org_applications (org_application_id,
            org_opening_id, application_number, org_applicant_id,
            application_state, snapshot, current_stage_id)
        VALUES ($1, $2, 1, $3, 'in_pipeline', '{"display_name":"Ada"}', $4)`,
		application, opening, applicant, stage)
	exec(t, owner, `INSERT INTO vetchium.org_engagement_assignments (
            assignment_id, engagement_id, org_opening_id, org_opening_stage_id,
            assigned_by)
        VALUES ($1, $2, $3, $4, $5)`, assignment, engagement, opening, stage, user)
	exec(t, owner, `INSERT INTO vetchium.org_application_routes (
            org_application_id, route_id, assignment_id)
        VALUES ($1, $2, $3)`, application, work, assignment)
	exec(t, owner, `INSERT INTO vetchium.org_interviews (org_interview_id,
            org_application_id, interview_number, org_opening_stage_id,
            starts_at, duration_minutes, interview_mode, location,
            performer_engagement_id)
        VALUES ($1, $2, 1, $3, now() + interval '1 day', 60, 'in_person',
            'Berlin', $4)`, interview, application, stage, engagement)
	return hubUser, work, interview
}

// elsewhere is a directory that homes every principal at usa1.
type elsewhere struct{}

func (elsewhere) ResolvePrincipal(
	_ context.Context, request directoryspec.ResolvePrincipalRequest,
) (directoryclient.PrincipalRoute, *problem.Details, error) {
	return directoryclient.PrincipalRoute{
		ResolvePrincipalResponse: directoryspec.ResolvePrincipalResponse{
			PrincipalType:  request.PrincipalType,
			PrincipalDID:   request.PrincipalDID,
			CountryShardID: 101,
		},
		HomeTenantID: "usa1",
	}, nil, nil
}

func pools(t *testing.T) (*pgxpool.Pool, *pgxpool.Pool) {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE vetchium_app")
		return err
	}
	app, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	return shardtest.OwnerPool(t, databaseURL), app
}

func newID(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func exec(t *testing.T, owner *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := owner.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// seedOrg seeds an active Org with a verified domain and removes it and the
// rows about it afterwards.
func seedOrg(t *testing.T, owner *pgxpool.Pool) (pgtype.UUID, string) {
	t.Helper()
	did := newID(t)
	text := dbvalue.FormatUUID(did)
	domain := "shard-" + text[len(text)-12:] + ".example"
	exec(t, owner, `INSERT INTO vetchium.orgs (org_did, display_name, country,
            default_language, org_state, org_plan_oid)
        VALUES ($1, 'Shard Test', 'DE', 'de-DE', 'active', 'org-free-tier')`, did)
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM vetchium.audit_events WHERE subject_org_did = $1`,
			`DELETE FROM vetchium.federation_outbox
             WHERE destination_principal_did = $1`,
			`DELETE FROM vetchium.orgs WHERE org_did = $1`,
		} {
			_, _ = owner.Exec(context.Background(), sql, did)
		}
	})
	exec(t, owner, `INSERT INTO vetchium.org_domains (org_did, domain,
            verification_token, last_verified_at, last_conclusive_at,
            next_check_at)
        VALUES ($1, $2, 'abcdefghijklmnopqrstuvwxyz', now(), now(),
            now() + interval '1 day')`, did, domain)
	return did, domain
}

// seedEngagement seeds an active engagement of consumer with a provider that
// another tenant homes.
func seedEngagement(
	t *testing.T, owner *pgxpool.Pool, consumer, provider pgtype.UUID,
) pgtype.UUID {
	t.Helper()
	id := newID(t)
	// An event left in the outbox would be claimed by another package's
	// deliverer test, which shares the database.
	t.Cleanup(func() {
		_, _ = owner.Exec(context.Background(), `DELETE FROM vetchium.federation_outbox
            WHERE destination_principal_did = $1`, provider)
	})
	exec(t, owner, `INSERT INTO vetchium.org_engagements (engagement_id,
            consumer_org_did, provider_org_did, provider_domain,
            provider_display_name, capability_oid, engagement_state,
            expires_at)
        VALUES ($1, $2, $3, 'scouts.example', 'Talent Scouts', 'sourcing',
            'active', now() + interval '30 days')`, id, consumer, provider)
	return id
}

func runCommand(
	t *testing.T, app *pgxpool.Pool, registry *commands.Registry,
	authority pgtype.UUID, kind federationspec.CommandKind, aggregate string,
	payload any,
) pgtype.UUID {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	id := newID(t)
	response, err := commands.NewExecutor(commands.ExecutorConfig{
		Pool: app, TenantID: "sgp", Registry: registry, Directory: elsewhere{},
		Shards: shardtest.Holders{
			directoryspec.CountryShardID(shardtest.Number): "sgp", 101: "usa1",
		},
	}).Execute(context.Background(), commands.Command{
		CommandID: id, CorrelationID: id, SourceTenantID: "usa1", Kind: kind,
		InitiatorCountryShardID: 101, AuthorityCountryShardID: shardtest.Number,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalOrg, DID: authority,
		},
		AggregateID: aggregate, Payload: body,
	})
	if err != nil || response.Status != 200 {
		t.Fatalf("response = %d %s, %v", response.Status, response.Body, err)
	}
	return id
}
