package engagements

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
	"github.com/vetchium/src/typespec/orgs/marketplace"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
	"backend/internal/federation/commands"
	"backend/internal/federation/events"
	"backend/internal/shardtest"
)

// Every row of an engagement command has the consumer's number, and every row
// of the event about it the provider's.
func TestEngagementWritesTheOwnersNumberIntegration(t *testing.T) {
	owner, app := pools(t)
	consumer, _ := seedOrg(t, owner)
	provider := newID(t)
	engagement := seedEngagement(t, owner, consumer, provider)
	text := dbvalue.FormatUUID(engagement)
	registry := commands.NewRegistry()
	Register(registry)
	runCommand(t, app, registry, consumer, federationspec.EngagementEndKind, text,
		federationspec.EngagementEndPayload{
			EngagementActorPayload: federationspec.EngagementActorPayload{
				EngagementID: marketplace.EngagementID(text), Version: 1,
				ProviderOrgDID:      orgs.OrgDID(dbvalue.FormatUUID(provider)),
				ProviderDisplayName: "Talent Scouts", ActorDisplayName: "Sam",
			},
		})
	shardtest.RequireWritten(t, owner, shardtest.Number,
		[]string{"org_engagements", "audit_events", "federation_outbox"},
		`SELECT xmin::text FROM vetchium.org_engagements
        WHERE engagement_id = $1`, engagement)

	destination, _ := seedOrg(t, owner)
	projected := newID(t)
	now := time.Now().UTC()
	eventRegistry := events.NewRegistry()
	RegisterEvents(eventRegistry)
	receiver := events.NewReceiver(events.ReceiverConfig{
		Pool: app, TenantID: "sgp", Source: "mesh-api", Registry: eventRegistry,
		Directory: elsewhere{},
		Shards: shardtest.Holders{
			101: "usa1", directoryspec.CountryShardID(shardtest.Number): "sgp",
		},
	})
	receive := func(consumerDID pgtype.UUID, version int64, domain string) {
		t.Helper()
		payload, err := json.Marshal(federationspec.EngagementSnapshot{
			EngagementID: marketplace.EngagementID(dbvalue.FormatUUID(projected)),
			Version:      marketplace.EngagementVersion(version),
			Consumer: federationspec.EngagementSnapshotOrg{
				OrgDID: orgs.OrgDID(dbvalue.FormatUUID(consumerDID)),
				Domain: orgs.OrgDomain(domain), DisplayName: "Client",
			},
			Provider: federationspec.EngagementSnapshotOrg{
				OrgDID: orgs.OrgDID(dbvalue.FormatUUID(destination)),
				Domain: "scouts.example", DisplayName: "Talent Scouts",
			},
			Capability: "sourcing", State: marketplace.ProposedEngagement,
			ProposedAt: now, ExpiresAt: now.Add(time.Hour), UpdatedAt: now,
		})
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := receiver.Receive(context.Background(), events.Event{
			EventID: newID(t), SourceTenantID: "usa1",
			SourceCountryShardID:      101,
			DestinationCountryShardID: shardtest.Number,
			Kind:                      federationspec.EngagementChangedKind,
			Destination: events.Principal{
				Type: directoryspec.PrincipalOrg, DID: destination,
			},
			AggregateType:    federationspec.EngagementAggregate,
			AggregateID:      dbvalue.FormatUUID(projected),
			AggregateVersion: version, Payload: payload,
		})
		if err != nil || outcome != federationspec.EventApplied {
			t.Fatalf("receive = %q, %v", outcome, err)
		}
	}
	client := newID(t)
	receive(client, 1, "client.example")
	shardtest.RequireWritten(t, owner, shardtest.Number,
		[]string{"org_engagement_projections", "federation_inbox"},
		`SELECT xmin::text FROM vetchium.org_engagement_projections
        WHERE engagement_id = $1`, projected)

	// Another consumer that knows the engagement's id changes nothing.
	receive(newID(t), 2, "intruder.example")
	var version int32
	var domain string
	if err := owner.QueryRow(context.Background(), `SELECT version,
            consumer_domain FROM vetchium.org_engagement_projections
        WHERE engagement_id = $1`, projected).Scan(&version, &domain); err != nil ||
		version != 1 || domain != "client.example" {
		t.Fatalf("projection = %d %s, %v", version, domain, err)
	}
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
