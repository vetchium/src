// Package agencycontacts carries an agency's Contacts between tenants
// (agent-guides/marketplace.md, Agency contacts). The agency's tenant is
// authoritative for the Contact and its notes; the Hub user's tenant keeps one
// pointer per Contact so the requests setting and deletion notices reach the
// agency (MKT-DAT-003), and no Hub API returns it (MKT-CON-006).
package agencycontacts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/orgs/marketplace/contacts"
	"github.com/vetchium/src/typespec/orgs/openings"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/events"
)

// Notice is what a pointer event tells the Hub user by email
// (MKT-CNV-008, MKT-REQ-010).
type Notice int

const (
	NoNotice Notice = iota
	// NoticeMessage is an agency message, which also counts as unread.
	NoticeMessage
	// NoticeRequest is a new agency chat request.
	NoticeRequest
	// NoticeRequestAccepted is the agency accepting the Hub user's request.
	NoticeRequestAccepted
)

// SyncPointer reports a Contact's current state to the Hub user's tenant:
// it takes the Contact's next pointer version and reads what the pointer
// carries, so every event supersedes the last whatever changed. Call it in
// the transaction that changes the Contact, its conversation, or its chat
// requests, beside that change's audit event.
func SyncPointer(
	ctx context.Context, q sqlc.Querier, orgDID, hubDID pgtype.UUID,
	notice Notice,
) error {
	row, err := q.NextOrgContactPointer(ctx, sqlc.NextOrgContactPointerParams{
		OrgDid: orgDID, HubUserDid: hubDID,
		NewMessage: notice == NoticeMessage,
	})
	if err != nil {
		return fmt.Errorf("take agency pointer version: %w", err)
	}
	payload := federationspec.AgencyPointerChangedPayload{
		AgencyOrgDID:            orgs.OrgDID(dbvalue.FormatUUID(row.OrgDid)),
		HubUserDID:              hub.HubUserDID(dbvalue.FormatUUID(row.HubUserDid)),
		Present:                 true,
		AgencyMessageCount:      row.AgencyMessageCount,
		NewAgencyRequest:        notice == NoticeRequest,
		RequestAcceptedByAgency: notice == NoticeRequestAccepted,
	}
	request, err := q.GetLatestOrgChatRequest(ctx, sqlc.GetLatestOrgChatRequestParams{
		OrgDid: orgDID, HubUserDid: hubDID,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return fmt.Errorf("read latest chat request: %w", err)
	default:
		pointer := PointerRequest(request.VetchiumOrgChatRequest)
		payload.Request = &pointer
		if !row.HasConversation {
			// Only the conversation records the agency's name; a request
			// alone carries it as it is now.
			agency, err := q.GetAgencyDetails(ctx, orgDID)
			if err != nil {
				return fmt.Errorf("read agency: %w", err)
			}
			payload.AgencyDisplayName = agency.DisplayName
			payload.AgencyDomain = orgs.OrgDomain(agency.Domain)
		}
	}
	if row.HasConversation {
		window := Window(row.HubActivityAt, row.AgencyActivityAt, row.WindowSeconds)
		payload.AgencyMayWriteUntil = window.AgencyUntil
		payload.HubMayWriteUntil = window.HubUntil
		suggestions, err := q.ListOrgConversationSuggestions(ctx,
			sqlc.ListOrgConversationSuggestionsParams{OrgDid: orgDID, HubUserDid: hubDID})
		if err != nil {
			return fmt.Errorf("list conversation suggestions: %w", err)
		}
		payload.HasConversation = true
		payload.AgencyDisplayName = row.RecordedAgencyName.String
		payload.AgencyDomain = orgs.OrgDomain(row.RecordedAgencyDomain.String)
		at := row.LastActivityAt.Time.UTC()
		payload.LastActivityAt = &at
		if row.ReadOnlyReason.Valid {
			reason := contacts.ConversationReadOnlyReason(row.ReadOnlyReason.String)
			payload.ReadOnlyReason = &reason
		}
		payload.Suggestions = make([]federationspec.AgencyPointerSuggestion, 0, len(suggestions))
		for _, suggestion := range suggestions {
			payload.Suggestions = append(payload.Suggestions,
				federationspec.AgencyPointerSuggestion{
					ConsumerDomain: orgs.OrgDomain(suggestion.ConsumerDomain),
					OpeningNumber:  openings.OpeningNumber(suggestion.OpeningNumber),
					SentAt:         suggestion.SentAt.Time.UTC(),
				})
		}
	}
	// A request is activity too, so a new one on an old conversation lists
	// first.
	if payload.Request != nil && (payload.LastActivityAt == nil ||
		payload.Request.SentAt.After(*payload.LastActivityAt)) {
		at := payload.Request.SentAt
		payload.LastActivityAt = &at
	}
	return enqueuePointer(ctx, q, row.HubUserDid, row.PointerVersion, payload)
}

// RemovePointer reports a deleted Contact; version is the pointer version
// the Contact had, which the removal supersedes.
func RemovePointer(
	ctx context.Context, q sqlc.Querier, orgDID, hubDID pgtype.UUID,
	version int64,
) error {
	return enqueuePointer(ctx, q, hubDID, version+1,
		federationspec.AgencyPointerChangedPayload{
			AgencyOrgDID: orgs.OrgDID(dbvalue.FormatUUID(orgDID)),
			HubUserDID:   hub.HubUserDID(dbvalue.FormatUUID(hubDID)),
		})
}

// PairID is federationspec.ContactAggregateID for database DIDs.
func PairID(orgDID, hubDID pgtype.UUID) string {
	return federationspec.ContactAggregateID(
		orgs.OrgDID(dbvalue.FormatUUID(orgDID)),
		hub.HubUserDID(dbvalue.FormatUUID(hubDID)))
}

func enqueuePointer(
	ctx context.Context, q sqlc.Querier, hubDID pgtype.UUID, version int64,
	payload federationspec.AgencyPointerChangedPayload,
) error {
	_, err := events.Enqueue(ctx, q, events.Outgoing{
		Kind: federationspec.AgencyPointerChangedKind,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: hubDID,
		},
		AggregateType:    federationspec.AgencyPointerAggregate,
		AggregateID:      federationspec.ContactAggregateID(payload.AgencyOrgDID, payload.HubUserDID),
		AggregateVersion: version,
		Payload:          payload,
	})
	if err != nil {
		return fmt.Errorf("enqueue agency pointer: %w", err)
	}
	return nil
}

// RegisterEvents adds the pointer and message-deleted events and the two
// notices the Hub user's tenant sends back.
func RegisterEvents(registry *events.Registry) {
	registry.Register(federationspec.AgencyPointerChangedKind,
		applyPointer, pointerOrigin)
	registry.Register(federationspec.HubAccountDeletedKind,
		applyAccountDeleted, accountDeletedOrigin)
	registry.Register(federationspec.HubAgencyRequestsChangedKind,
		applyRequestsChanged, requestsChangedOrigin)
	registry.Register(federationspec.AgencyMessageDeletedKind,
		applyAgencyMessageDeleted, pointerOrigin)
}

func decodePayload(event events.Event, payload interface{ Validate() []string }) error {
	decoder := json.NewDecoder(bytes.NewReader(event.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(payload); err != nil ||
		decoder.Decode(&struct{}{}) != io.EOF {
		return fmt.Errorf("decode %s payload: %v", event.Kind, err)
	}
	if fields := payload.Validate(); len(fields) > 0 {
		return fmt.Errorf("invalid %s payload: %v", event.Kind, fields)
	}
	return nil
}

func principalFor(kind directoryspec.PrincipalType, did string) (events.Principal, bool) {
	parsed, err := dbvalue.ParseUUID(did)
	if err != nil {
		return events.Principal{}, false
	}
	return events.Principal{Type: kind, DID: parsed}, true
}

func payloadField(event events.Event, field string) string {
	var payload map[string]any
	if json.Unmarshal(event.Payload, &payload) != nil {
		return ""
	}
	value, _ := payload[field].(string)
	return value
}

// pointerOrigin is the agency Org, the Contact's authority.
func pointerOrigin(event events.Event) (events.Principal, bool) {
	return principalFor(directoryspec.PrincipalOrg, payloadField(event, "agency_org_did"))
}

// requestsChangedOrigin is the Hub user, whose setting it reports.
func requestsChangedOrigin(event events.Event) (events.Principal, bool) {
	return principalFor(directoryspec.PrincipalHubUser, payloadField(event, "hub_user_did"))
}

// accountDeletedOrigin is the Hub user, whose account the notice reports
// gone. The account row may be gone from its home tenant by the time the
// event arrives, so a notice this tenant sends itself names the agency Org it
// is delivered to, which this tenant homes; a tenant's own outbox is the proof
// that the notice is its own.
func accountDeletedOrigin(event events.Event) (events.Principal, bool) {
	if event.SourceTenantID == event.TenantID {
		return event.Destination, event.Destination.Type == directoryspec.PrincipalOrg
	}
	return principalFor(directoryspec.PrincipalHubUser, payloadField(event, "hub_user_did"))
}

// applyPointer runs at the Hub user's tenant. An account that does not exist
// is answered with the deletion notice (MKT-DAT-013); one that turned agency
// requests off tells the agency at once (MKT-DAT-006).
func applyPointer(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.AgencyPointerChangedPayload
	if err := decodePayload(event, &payload); err != nil {
		return err
	}
	hubDID, err := dbvalue.ParseUUID(string(payload.HubUserDID))
	if err != nil {
		return err
	}
	orgDID, err := dbvalue.ParseUUID(string(payload.AgencyOrgDID))
	if err != nil {
		return err
	}
	if event.Destination.Type != directoryspec.PrincipalHubUser ||
		event.Destination.DID != hubDID ||
		event.AggregateType != federationspec.AgencyPointerAggregate ||
		event.AggregateID != federationspec.ContactAggregateID(payload.AgencyOrgDID, payload.HubUserDID) {
		return fmt.Errorf("agency-pointer-changed envelope does not match its payload")
	}
	q := sqlc.New(tx)
	if !payload.Present {
		if _, err := q.DeleteHubAgencyPointer(ctx, sqlc.DeleteHubAgencyPointerParams{
			HubUserDid: hubDID, AgencyOrgDid: orgDID,
		}); err != nil {
			return fmt.Errorf("delete agency pointer: %w", err)
		}
		return nil
	}
	state, err := q.GetHubUserAgencyState(ctx, hubDID)
	if errors.Is(err, pgx.ErrNoRows) {
		return enqueueAccountDeleted(ctx, q, orgDID, hubDID)
	}
	if err != nil {
		return fmt.Errorf("read agency requests setting: %w", err)
	}

	lastActivity := pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
	if payload.LastActivityAt != nil {
		lastActivity = pgtype.Timestamptz{Time: *payload.LastActivityAt, Valid: true}
	}
	var readOnly pgtype.Text
	if payload.ReadOnlyReason != nil {
		readOnly = pgtype.Text{String: string(*payload.ReadOnlyReason), Valid: true}
	}
	suggestions := payload.Suggestions
	if suggestions == nil {
		suggestions = []federationspec.AgencyPointerSuggestion{}
	}
	suggestionsBytes, err := json.Marshal(suggestions)
	if err != nil {
		return fmt.Errorf("encode pointer suggestions: %w", err)
	}
	// Events of one pair apply one at a time, under its watermark, and a
	// superseded one never applies; the count of the newer one covers it.
	seen, err := q.GetHubAgencyPointerMessageCount(ctx,
		sqlc.GetHubAgencyPointerMessageCountParams{
			HubUserDid: hubDID, AgencyOrgDid: orgDID,
		})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read agency message count: %w", err)
	}
	newMessages := payload.AgencyMessageCount - seen
	// A lower count is of a Contact that was created again.
	if newMessages < 0 {
		newMessages = payload.AgencyMessageCount
	}
	var request []byte
	if payload.Request != nil {
		if request, err = json.Marshal(payload.Request); err != nil {
			return fmt.Errorf("encode pointer request: %w", err)
		}
	}

	if _, err := q.UpsertHubAgencyPointer(ctx, sqlc.UpsertHubAgencyPointerParams{
		HubUserDid:          hubDID,
		AgencyOrgDid:        orgDID,
		AgencyDisplayName:   payload.AgencyDisplayName,
		AgencyDomain:        string(payload.AgencyDomain),
		HasConversation:     payload.HasConversation,
		Request:             request,
		AgencyMayWriteUntil: dbvalue.NullTimestamp(payload.AgencyMayWriteUntil),
		HubMayWriteUntil:    dbvalue.NullTimestamp(payload.HubMayWriteUntil),
		LastActivityAt:      lastActivity,
		UnreadCount:         newMessages,
		ReadOnlyReason:      readOnly,
		Suggestions:         suggestionsBytes,
		PointerVersion:      event.AggregateVersion,
		AgencyMessageCount:  payload.AgencyMessageCount,
	}); err != nil {
		return fmt.Errorf("upsert agency pointer: %w", err)
	}

	kind := noticeKind(payload, newMessages)
	if kind != "" && payload.AgencyDisplayName != "" {
		if err := q.InsertHubMessageNotice(ctx, sqlc.InsertHubMessageNoticeParams{
			HubUserDid:        hubDID,
			Kind:              kind,
			AgencyDisplayName: payload.AgencyDisplayName,
		}); err != nil {
			return fmt.Errorf("insert message notice: %w", err)
		}
	}

	if state.AgenciesMayMessage {
		return nil
	}
	return EnqueueRequestsState(ctx, q, RequestsState{
		OrgDID: orgDID, HubUserDID: hubDID,
		Version: state.AgenciesMayMessageVersion, RequestsOff: true,
	})
}

// Notice kinds as hub_message_notices stores them.
const (
	NoticeKindMessage         = "message"
	NoticeKindRequest         = "request"
	NoticeKindRequestAccepted = "request_accepted"
)

func noticeKind(
	payload federationspec.AgencyPointerChangedPayload, newMessages int32,
) string {
	switch {
	case newMessages > 0:
		return NoticeKindMessage
	case payload.NewAgencyRequest:
		return NoticeKindRequest
	case payload.RequestAcceptedByAgency:
		return NoticeKindRequestAccepted
	}
	return ""
}

func enqueueAccountDeleted(
	ctx context.Context, q sqlc.Querier, orgDID, hubDID pgtype.UUID,
) error {
	_, err := events.Enqueue(ctx, q, events.Outgoing{
		Kind:             federationspec.HubAccountDeletedKind,
		Destination:      events.Principal{Type: directoryspec.PrincipalOrg, DID: orgDID},
		AggregateType:    federationspec.HubAccountAggregate,
		AggregateID:      dbvalue.FormatUUID(hubDID),
		AggregateVersion: 1,
		Payload: federationspec.HubAccountDeletedPayload{
			HubUserDID: hub.HubUserDID(dbvalue.FormatUUID(hubDID)),
		},
	})
	if err != nil {
		return fmt.Errorf("enqueue deletion notice: %w", err)
	}
	return nil
}

// RequestsState is the Hub user's "Agencies may send me chat requests" as one agency
// Contact keeps it.
type RequestsState struct {
	OrgDID, HubUserDID pgtype.UUID
	// Version is the setting's version.
	Version     int64
	RequestsOff bool
}

// EnqueueRequestsState tells the agency of a pointer the state of the
// setting. Call it in the transaction that creates the pointer or changes the
// setting.
func EnqueueRequestsState(ctx context.Context, q sqlc.Querier, s RequestsState) error {
	return EnqueueRequestsStates(ctx, q, []RequestsState{s})
}

// EnqueueRequestsStates is EnqueueRequestsState for several pointers.
func EnqueueRequestsStates(ctx context.Context, q sqlc.Querier, states []RequestsState) error {
	outgoing := make([]events.Outgoing, len(states))
	for index, s := range states {
		outgoing[index] = events.Outgoing{
			Kind:             federationspec.HubAgencyRequestsChangedKind,
			Destination:      events.Principal{Type: directoryspec.PrincipalOrg, DID: s.OrgDID},
			AggregateType:    federationspec.AgencyContactRequestsAggregate,
			AggregateID:      PairID(s.OrgDID, s.HubUserDID),
			AggregateVersion: s.Version,
			Payload: federationspec.HubAgencyRequestsChangedPayload{
				AgencyOrgDID: orgs.OrgDID(dbvalue.FormatUUID(s.OrgDID)),
				HubUserDID:   hub.HubUserDID(dbvalue.FormatUUID(s.HubUserDID)),
				RequestsOff:  s.RequestsOff,
			},
		}
	}
	if err := events.EnqueueAll(ctx, q, outgoing); err != nil {
		return fmt.Errorf("enqueue agency requests state: %w", err)
	}
	return nil
}

// applyAccountDeleted runs at the agency's tenant: the notes on the person go
// at once; a Contact whose conversation remains stays, its conversation
// read-only with the reason, and every other Contact of the person goes
// (MKT-DAT-012, MKT-CON-004, MKT-CNV-011).
func applyAccountDeleted(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubAccountDeletedPayload
	if err := decodePayload(event, &payload); err != nil {
		return err
	}
	hubDID, err := dbvalue.ParseUUID(string(payload.HubUserDID))
	if err != nil {
		return err
	}
	if event.Destination.Type != directoryspec.PrincipalOrg ||
		event.AggregateType != federationspec.HubAccountAggregate ||
		event.AggregateID != string(payload.HubUserDID) {
		return fmt.Errorf("hub-account-deleted envelope does not match its payload")
	}
	q := sqlc.New(tx)
	if err := q.ForgetAccountCountryShard(ctx, hubDID); err != nil {
		return fmt.Errorf("forget a deleted account: %w", err)
	}
	if _, err := q.DeleteOrgContactNotesOfPerson(ctx,
		sqlc.DeleteOrgContactNotesOfPersonParams{
			OrgDid: event.Destination.DID, HubUserDid: hubDID,
		}); err != nil {
		return fmt.Errorf("delete notes of a deleted account: %w", err)
	}
	if _, err := q.MarkOrgConversationsHubUserDeleted(ctx,
		sqlc.MarkOrgConversationsHubUserDeletedParams{
			OrgDid: event.Destination.DID, HubUserDid: hubDID,
		}); err != nil {
		return fmt.Errorf("mark conversations of a deleted account: %w", err)
	}
	if _, err := q.DeleteOrgContactsWithoutConversationOfPerson(ctx,
		sqlc.DeleteOrgContactsWithoutConversationOfPersonParams{
			OrgDid: event.Destination.DID, HubUserDid: hubDID,
		}); err != nil {
		return fmt.Errorf("delete contacts of a deleted account: %w", err)
	}
	return nil
}

// applyRequestsChanged runs at the agency's tenant and stores the Hub user's
// setting on the Contact. A Contact that is gone has nothing to store it on.
func applyRequestsChanged(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubAgencyRequestsChangedPayload
	if err := decodePayload(event, &payload); err != nil {
		return err
	}
	hubDID, err := dbvalue.ParseUUID(string(payload.HubUserDID))
	if err != nil {
		return err
	}
	orgDID, err := dbvalue.ParseUUID(string(payload.AgencyOrgDID))
	if err != nil {
		return err
	}
	if event.Destination.Type != directoryspec.PrincipalOrg ||
		event.Destination.DID != orgDID ||
		event.AggregateType != federationspec.AgencyContactRequestsAggregate ||
		event.AggregateID != federationspec.ContactAggregateID(payload.AgencyOrgDID, payload.HubUserDID) {
		return fmt.Errorf("hub-agency-requests-changed envelope does not match its payload")
	}
	if _, err := sqlc.New(tx).SetOrgContactRequestsOff(ctx,
		sqlc.SetOrgContactRequestsOffParams{
			OrgDid: orgDID, HubUserDid: hubDID, RequestsOff: payload.RequestsOff,
		}); err != nil {
		return fmt.Errorf("store agency requests state: %w", err)
	}
	return nil
}
