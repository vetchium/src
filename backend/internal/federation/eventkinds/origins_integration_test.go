package eventkinds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
	"backend/internal/federation/events"
	"backend/internal/shardtest"
)

// The sender is homed in sgp under shardtest.Sender, the victim elsewhere.
type homes map[string]directoryspec.CountryShardID

func (h homes) ResolvePrincipal(
	_ context.Context, request directoryspec.ResolvePrincipalRequest,
) (directoryclient.PrincipalRoute, *problem.Details, error) {
	number, ok := h[string(request.PrincipalDID)]
	if !ok {
		details := coordinatorproblem.DirectoryEntryNotFoundError
		return directoryclient.PrincipalRoute{}, &details, nil
	}
	return directoryclient.PrincipalRoute{
		ResolvePrincipalResponse: directoryspec.ResolvePrincipalResponse{
			CountryShardID: number,
		},
	}, nil, nil
}

// destinations homes every destination under Number, which the receiving
// tenant holds.
type destinations struct{}

func (destinations) CountryShard(
	context.Context, *sqlc.Queries, events.Principal,
) (int32, error) {
	return shardtest.Number, nil
}

// A kind's origin and its handler read one decoding of the payload. A second
// key that differs only in case overrides the first for both, so an event
// that names another tenant's account that way is refused for that account.
func TestNoKindTakesItsOriginFromAnotherReadingIntegration(t *testing.T) {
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
	app, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)

	// %s is the value of a payload object; the key is the account's field.
	accounts := map[federationspec.EventKind]struct {
		key, payload string
		kind         directoryspec.PrincipalType
	}{
		federationspec.HubApplicationChangedKind:    {"org_did", `{%s}`, directoryspec.PrincipalOrg},
		federationspec.HubApplicationRemovedKind:    {"org_did", `{%s}`, directoryspec.PrincipalOrg},
		federationspec.EngagementChangedKind:        {"org_did", `{"consumer":{%s}}`, directoryspec.PrincipalOrg},
		federationspec.AgencyPointerChangedKind:     {"agency_org_did", `{%s}`, directoryspec.PrincipalOrg},
		federationspec.HubAccountDeletedKind:        {"hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubAccountModeratedKind:      {"hub_user_did", `{"suspended":true,%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubAgencyRequestsChangedKind: {"hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.AgencyMessageDeletedKind:     {"agency_org_did", `{%s}`, directoryspec.PrincipalOrg},
		federationspec.HubReplyEditedKind:           {"author_hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubReplyRemovedKind:          {"author_hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubReplyModeratedKind:        {"author_hub_user_did", `{"hidden":true,%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubPostRemovedKind:           {"owner_hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubPostQuotedKind:            {"quoter_hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubPostUnquotedKind:          {"quoter_hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubPostRepeatedKind:          {"repeater_hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubPostUnrepeatedKind:        {"repeater_hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubFollowEndedKind:           {"follower_hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubRelationshipChangedKind:   {"owner_hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
		federationspec.HubTimelinePostAddedKind:     {"author_hub_user_did", `{%s}`, directoryspec.PrincipalHubUser},
	}

	registry := Registry()
	for _, kind := range registry.Kinds() {
		if _, ok := accounts[kind]; !ok {
			t.Errorf("no payload for %s", kind)
		}
	}
	known := homes{}
	receiver := events.NewReceiver(events.ReceiverConfig{
		Pool: app, TenantID: "usa1", Source: "test", Registry: registry,
		Locator: destinations{}, Directory: known,
		Shards: shardtest.Receiving("usa1"),
	})
	newDID := func() pgtype.UUID {
		did, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return did
	}
	var sent []pgtype.UUID
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM vetchium.audit_events WHERE entity_id = ANY($1::text[])`,
			`DELETE FROM vetchium.federation_inbox WHERE event_id::text = ANY($1)`,
		} {
			ids := make([]string, len(sent))
			for i, id := range sent {
				ids[i] = dbvalue.FormatUUID(id)
			}
			if _, err := owner.Exec(ctx, sql, ids); err != nil {
				t.Error(err)
			}
		}
	})
	receive := func(kind federationspec.EventKind, payload string) (pgtype.UUID, error) {
		event := events.Event{
			EventID: newDID(), SourceTenantID: "sgp", Kind: kind,
			SourceCountryShardID:      shardtest.Sender,
			DestinationCountryShardID: shardtest.Number,
			Destination: events.Principal{
				Type: directoryspec.PrincipalHubUser, DID: newDID(),
			},
			AggregateType: "test_aggregate",
			AggregateID:   dbvalue.FormatUUID(newDID()), AggregateVersion: 1,
			Payload: json.RawMessage(payload),
		}
		sent = append(sent, event.EventID)
		_, err := receiver.Receive(ctx, event)
		if errors.Is(err, events.ErrWrongDestinationForm) {
			event.Destination = events.Principal{}
			_, err = receiver.Receive(ctx, event)
		}
		return event.EventID, err
	}

	for _, kind := range slices.Sorted(maps.Keys(accounts)) {
		account := accounts[kind]
		sender, victim := dbvalue.FormatUUID(newDID()), dbvalue.FormatUUID(newDID())
		known[sender] = directoryspec.CountryShardID(shardtest.Sender)
		known[victim] = directoryspec.CountryShardID(shardtest.Elsewhere)
		own := fmt.Sprintf(`%q:%q`, account.key, sender)

		// The sender's own account is accepted as the origin, so the key in
		// this table is the one the kind reads.
		if _, err := receive(kind, fmt.Sprintf(account.payload, own)); errors.Is(
			err, events.ErrOriginMismatch) ||
			(err != nil && strings.Contains(err.Error(), "names no origin")) {
			t.Errorf("%s with its own account = %v", kind, err)
		}
		event, err := receive(kind, fmt.Sprintf(account.payload,
			own+fmt.Sprintf(`,%q:%q`, strings.ToUpper(account.key), victim)))
		if !errors.Is(err, events.ErrOriginMismatch) {
			t.Errorf("%s naming a victim = %v", kind, err)
		}
		var recorded int
		if err := owner.QueryRow(ctx, `SELECT count(*)
            FROM vetchium.federation_inbox WHERE event_id = $1`,
			event).Scan(&recorded); err != nil || recorded != 0 {
			t.Errorf("%s left %d receipts, %v", kind, recorded, err)
		}
	}
}
