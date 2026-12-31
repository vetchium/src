package agencycontacts

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"

	"backend/internal/dbvalue"
	"backend/internal/federation/events"
	"backend/internal/shardtest"
)

// A tenant's own notice of a deleted Hub user proves its source number by the
// user's row, or, once the row is gone, by the tenant holding that number.
// The user's number need not be the agency's.
func TestLocalAccountDeletionProvesTheHubUsersNumberIntegration(t *testing.T) {
	f := newFixture(t)
	const userNumber, otherNumber, elsewhere int32 = 7, 8, 9
	registry := events.NewRegistry()
	RegisterEvents(registry)
	receiver := events.NewReceiver(events.ReceiverConfig{
		Pool: f.app, TenantID: "usa1", Source: "test", Registry: registry,
		Shards: shardtest.Holders{
			directoryspec.CountryShardID(shardtest.Number): "usa1",
			directoryspec.CountryShardID(userNumber):       "usa1",
			directoryspec.CountryShardID(otherNumber):      "usa1",
			directoryspec.CountryShardID(elsewhere):        "deu",
		},
	})
	agency := f.agency(t)

	receive := func(hubDID pgtype.UUID, source int32) error {
		t.Helper()
		payload, err := json.Marshal(federationspec.HubAccountDeletedPayload{
			HubUserDID: hub.HubUserDID(dbvalue.FormatUUID(hubDID)),
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = receiver.Receive(context.Background(), events.Event{
			EventID: newID(t), SourceTenantID: "usa1",
			SourceCountryShardID:      source,
			DestinationCountryShardID: shardtest.Number,
			Kind:                      federationspec.HubAccountDeletedKind,
			Destination: events.Principal{
				Type: directoryspec.PrincipalOrg, DID: agency,
			},
			AggregateType:    federationspec.HubAccountAggregate,
			AggregateID:      dbvalue.FormatUUID(hubDID),
			AggregateVersion: 1, Payload: payload,
		})
		return err
	}
	user := func(number int32) pgtype.UUID {
		t.Helper()
		did := newID(t)
		raw := dbvalue.FormatUUID(did)
		suffix := hex.EncodeToString(did.Bytes[10:])
		f.exec(t, `INSERT INTO vetchium.hub_users
            (hub_user_did, handle, email_address, email_digest, display_name,
             password_hash, resident_country, hub_plan_oid, country_shard_id)
            VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Leaving',
                    'test-hash', 'SG', 'hub-free-tier', $4)`,
			did, suffix[:8]+"-"+suffix[:11], "gone-"+raw+"@example.com", number)
		t.Cleanup(func() {
			f.exec(t, `DELETE FROM vetchium.hub_users
                WHERE hub_user_did = $1`, did)
		})
		return did
	}

	if err := receive(user(userNumber), userNumber); err != nil {
		t.Fatalf("with the user's row = %v", err)
	}
	if err := receive(newID(t), userNumber); err != nil {
		t.Fatalf("with the row deleted = %v", err)
	}
	for name, err := range map[string]error{
		"another number than the row's": receive(user(otherNumber), userNumber),
		"a number held elsewhere":       receive(newID(t), elsewhere),
	} {
		if !errors.Is(err, events.ErrOriginMismatch) {
			t.Errorf("%s = %v", name, err)
		}
	}
}

// Every row of an applied account deletion has the agency's number.
func TestAccountDeletionWritesTheAgencysNumberIntegration(t *testing.T) {
	f := newFixture(t)
	agency := f.agency(t)
	gone := newID(t)
	f.contact(t, agency, gone, true)
	f.accountDeleted(t, agency, gone)
	shardtest.RequireWritten(t, f.owner, shardtest.Number,
		[]string{"org_conversations", "federation_inbox"},
		`SELECT xmin::text FROM vetchium.federation_inbox
        WHERE aggregate_id = $1`, dbvalue.FormatUUID(gone))
}
