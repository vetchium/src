package agencycontacts

import (
	"context"
	"encoding/json"
	"testing"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/orgs"

	"backend/internal/dbvalue"
	"backend/internal/federation/events"
	"backend/internal/shardtest"
)

func TestAgencyMessageDeletedAuditsWithoutTheTextIntegration(t *testing.T) {
	f := newFixture(t)
	agencyDID, hubDID := f.agency(t), newID(t)
	// The receiver applies only events for a Hub user this tenant homes.
	f.exec(t, `INSERT INTO vetchium.hub_users (hub_user_did, handle,
        email_address, email_digest, display_name, password_hash,
        resident_country, hub_plan_oid)
        VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Ada Lovelace',
            'test-hash', 'SG', 'hub-free-tier')`,
		hubDID, handleOf(hubDID), "ada-"+handleOf(hubDID)+"@contacts.example")
	t.Cleanup(func() {
		ctx := context.Background()
		for _, sql := range []string{
			`DELETE FROM vetchium.audit_events WHERE subject_hub_user_did = $1`,
			`DELETE FROM vetchium.federation_event_watermarks
             WHERE destination_principal_did = $1`,
			`DELETE FROM vetchium.hub_users WHERE hub_user_did = $1`,
		} {
			if _, err := f.owner.Exec(ctx, sql, hubDID); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})
	payload := federationspec.AgencyMessageDeletedPayload{
		AgencyOrgDID:  orgs.OrgDID(dbvalue.FormatUUID(agencyDID)),
		HubUserDID:    hub.HubUserDID(dbvalue.FormatUUID(hubDID)),
		AgencyDomain:  "scouts.example",
		MessageNumber: 4,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	event := events.Event{
		EventID: newID(t), SourceTenantID: "usa1",
		SourceCountryShardID:      shardtest.Number,
		DestinationCountryShardID: shardtest.Number,
		Kind:                      federationspec.AgencyMessageDeletedKind,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: hubDID,
		},
		AggregateType: federationspec.AgencyMessageAggregate,
		AggregateID: federationspec.AgencyMessageAggregateID(
			payload.AgencyOrgDID, payload.HubUserDID, payload.MessageNumber),
		AggregateVersion: 1, Payload: body,
	}
	for range 2 {
		outcome, err := f.receiver.Receive(context.Background(), event)
		if err != nil || (outcome != federationspec.EventApplied &&
			outcome != federationspec.EventDuplicate) {
			t.Fatalf("receive = %q, %v", outcome, err)
		}
	}
	if got := f.scalar(t, `SELECT string_agg(actor_type || ' ' || actor_id || ' ' ||
            entity_id || ' ' || (payload ->> 'deleted_by') || ' ' ||
            (payload ->> 'message_number') || ' ' || (payload ? 'deleted_text')::text,
            ',')
        FROM vetchium.audit_events
        WHERE action = 'hub.agency-conversation.message-deleted'
          AND subject_hub_user_did = $1`, hubDID); got !=
		"org "+dbvalue.FormatUUID(agencyDID)+" scouts.example agency 4 false" {
		t.Fatalf("audit = %s", got)
	}
}

// Two deliverers can hand a pair's events over in any order, and a superseded
// event never applies. The newer one's count still covers its message, and an
// event without a new message leaves the unread count alone.
func TestAgencyPointerCountsAMessageOfASupersededEventIntegration(t *testing.T) {
	f := newFixture(t)
	agencyDID, hubDID := f.agency(t), newID(t)
	f.exec(t, `INSERT INTO vetchium.hub_users (hub_user_did, handle,
        email_address, email_digest, display_name, password_hash,
        resident_country, hub_plan_oid)
        VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Ada Lovelace',
            'test-hash', 'SG', 'hub-free-tier')`,
		hubDID, handleOf(hubDID), "ada-"+handleOf(hubDID)+"@contacts.example")
	t.Cleanup(func() {
		ctx := context.Background()
		for _, sql := range []string{
			`DELETE FROM vetchium.audit_events WHERE subject_hub_user_did = $1`,
			`DELETE FROM vetchium.federation_event_watermarks
             WHERE destination_principal_did = $1`,
			`DELETE FROM vetchium.hub_users WHERE hub_user_did = $1`,
		} {
			if _, err := f.owner.Exec(ctx, sql, hubDID); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})
	conversation := true
	receive := func(version int64, messages int32) federationspec.EventDeliveryOutcome {
		t.Helper()
		payload := federationspec.AgencyPointerChangedPayload{
			AgencyOrgDID: orgs.OrgDID(dbvalue.FormatUUID(agencyDID)),
			HubUserDID:   hub.HubUserDID(dbvalue.FormatUUID(hubDID)),
			Present:      true, HasConversation: conversation,
			AgencyDisplayName: "Talent Scouts", AgencyDomain: "scouts.example",
			AgencyMessageCount: messages,
		}
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := f.receiver.Receive(context.Background(), events.Event{
			EventID: newID(t), SourceTenantID: "usa1",
			SourceCountryShardID:      shardtest.Number,
			DestinationCountryShardID: shardtest.Number,
			Kind:                      federationspec.AgencyPointerChangedKind,
			Destination: events.Principal{
				Type: directoryspec.PrincipalHubUser, DID: hubDID,
			},
			AggregateType: federationspec.AgencyPointerAggregate,
			AggregateID: federationspec.ContactAggregateID(
				payload.AgencyOrgDID, payload.HubUserDID),
			AggregateVersion: version, Payload: body,
		})
		if err != nil {
			t.Fatal(err)
		}
		return outcome
	}
	state := func() string {
		return f.scalar(t, `SELECT unread_count::text || ':' ||
            (SELECT count(*) FROM vetchium.hub_message_notices
             WHERE hub_user_did = $1 AND kind = 'message')::text
            FROM vetchium.hub_agency_pointers WHERE hub_user_did = $1`, hubDID)
	}

	receive(2, 2)
	if outcome := receive(1, 1); outcome != federationspec.EventSuperseded {
		t.Fatalf("older event = %q", outcome)
	}
	if got := state(); got != "2:1" {
		t.Fatalf("unread and notices = %s, want 2:1", got)
	}
	receive(3, 2)
	if got := state(); got != "2:1" {
		t.Fatalf("after an event without a message = %s, want 2:1", got)
	}
	conversation = false
	receive(4, 2)
	if got := state(); got != "0:1" {
		t.Fatalf("after the conversation ended = %s, want 0:1", got)
	}
}
