package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	hubmessages "github.com/vetchium/src/typespec/hub/messages"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	operationspec "github.com/vetchium/src/typespec/hub/operations"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/orgs/marketplace/contacts"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
	"backend/internal/shardtx"
)

const requestsPurpose = "hub:chat-requests:list"

// windowDays is the Hub tenant's conversation window in whole days.
func windowDays(s *hubruntime.Server) int32 {
	return int32(s.ConversationWindow / (24 * time.Hour))
}

// chatRequest is the Hub view of the request a pointer keeps; the pointer
// never holds the note (MKT-DAT-003).
func chatRequest(
	s *hubruntime.Server, agencyName, agencyDomain string, stored []byte,
) (hubmessages.HubChatRequest, error) {
	var request federationspec.AgencyPointerRequest
	if err := json.Unmarshal(stored, &request); err != nil {
		return hubmessages.HubChatRequest{}, fmt.Errorf("decode pointer request: %w", err)
	}
	return hubChatRequest(s, agencyName, agencyDomain, request), nil
}

func hubChatRequest(
	s *hubruntime.Server, agencyName, agencyDomain string,
	request federationspec.AgencyPointerRequest,
) hubmessages.HubChatRequest {
	return hubmessages.HubChatRequest{
		RequestNumber: request.RequestNumber,
		Direction:     request.Direction,
		State:         request.State,
		Opening: contacts.OpeningSuggestion{
			ConsumerDomain: request.ConsumerDomain,
			OpeningNumber:  request.OpeningNumber,
		},
		AgencyDisplayName: agencyName,
		AgencyDomain:      orgs.OrgDomain(agencyDomain),
		SentAt:            request.SentAt,
		AnsweredAt:        request.AnsweredAt,
		DeclineScope:      request.DeclineScope,
		BlockedUntil:      request.BlockedUntil,
		WindowDays:        windowDays(s),
	}
}

// requestCursor positions a page of requests; the Hub user has one pointer
// per agency, so the agency's domain breaks ties.
type requestCursor struct {
	HubUser   string     `json:"hub_user"`
	Direction string     `json:"direction"`
	Answered  bool       `json:"answered"`
	At        *time.Time `json:"at,omitempty"`
	Agency    string     `json:"agency,omitempty"`
}

func signRequests(s *hubruntime.Server, cursor requestCursor) (common.PaginationKey, error) {
	payload, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return common.PaginationKey(credentials.SignValue(
		s.CredentialSubkey("pagination"), requestsPurpose, payload)), nil
}

func verifyRequests(
	s *hubruntime.Server, key common.PaginationKey, hubUser, direction string,
) (requestCursor, bool) {
	payload, valid := credentials.VerifySignedValue(
		s.CredentialSubkey("pagination"), requestsPurpose, string(key))
	var cursor requestCursor
	if !valid || json.Unmarshal(payload, &cursor) != nil ||
		cursor.HubUser != hubUser || cursor.Direction != direction ||
		(cursor.At == nil) != (cursor.Agency == "") ||
		(!cursor.Answered && cursor.At == nil) {
		return requestCursor{}, false
	}
	return cursor, true
}

// ListChatRequests lists the Hub user's latest request with each agency in
// one direction: pending ones oldest first, then answered ones newest answer
// first.
func ListChatRequests(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubmessages.ListHubChatRequestsRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		identity, _ := middleware.HubIdentityFromContext(r.Context())
		hubUser, direction := dbvalue.FormatUUID(identity.UserDID), string(request.Direction)
		var cursor *requestCursor
		if request.PaginationKey != nil {
			found, valid := verifyRequests(s, *request.PaginationKey, hubUser, direction)
			if !valid {
				s.Problem(r.Context(), w, problem.InvalidPaginationKeyError)
				return
			}
			cursor = &found
		}
		limit := int(request.EffectiveLimit())
		response := hubmessages.ListHubChatRequestsResponse{Items: []hubmessages.HubChatRequest{}}
		var next *requestCursor
		if cursor == nil || !cursor.Answered {
			params := sqlc.ListHubPendingChatRequestsParams{
				HubUserDid: identity.UserDID, Direction: direction,
				PageLimit: int32(limit + 1),
			}
			if cursor != nil {
				params.AfterSentAt = dbvalue.Timestamp(*cursor.At)
				params.AfterAgencyDomain = dbvalue.Text(cursor.Agency)
			}
			rows, err := s.Queries.ListHubPendingChatRequests(r.Context(), params)
			if err != nil {
				s.InternalError(r.Context(), w, "list pending chat requests", err)
				return
			}
			for index, row := range rows {
				if index == limit {
					last := rows[index-1]
					at := last.SentAt.Time.UTC()
					next = &requestCursor{At: &at, Agency: last.AgencyDomain}
					break
				}
				item, err := chatRequest(s, row.AgencyDisplayName, row.AgencyDomain, row.Request)
				if err != nil {
					s.InternalError(r.Context(), w, "read pending chat request", err)
					return
				}
				response.Items = append(response.Items, item)
			}
		}
		if next == nil {
			remaining := limit - len(response.Items)
			params := sqlc.ListHubAnsweredChatRequestsParams{
				HubUserDid: identity.UserDID, Direction: direction,
				PageLimit: int32(remaining + 1),
			}
			if cursor != nil && cursor.Answered && cursor.At != nil {
				params.BeforeAnsweredAt = dbvalue.Timestamp(*cursor.At)
				params.BeforeAgencyDomain = dbvalue.Text(cursor.Agency)
			}
			rows, err := s.Queries.ListHubAnsweredChatRequests(r.Context(), params)
			if err != nil {
				s.InternalError(r.Context(), w, "list answered chat requests", err)
				return
			}
			for index, row := range rows {
				if index == remaining {
					next = &requestCursor{Answered: true}
					if index > 0 {
						last := rows[index-1]
						at := last.AnsweredAt.Time.UTC()
						next.At, next.Agency = &at, last.AgencyDomain
					}
					break
				}
				item, err := chatRequest(s, row.AgencyDisplayName, row.AgencyDomain, row.Request)
				if err != nil {
					s.InternalError(r.Context(), w, "read answered chat request", err)
					return
				}
				response.Items = append(response.Items, item)
			}
		}
		if next != nil {
			next.HubUser, next.Direction = hubUser, direction
			key, err := signRequests(s, *next)
			if err != nil {
				s.InternalError(r.Context(), w, "encode chat request cursor", err)
				return
			}
			response.NextPaginationKey = &key
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, response)
	}
}

// agencyRequest finds the pointer to the agency holding its request with the
// number; anything else is not found to the Hub user. The agency decides
// whether it is still pending, so a repeated answer replays rather than
// fails once the pointer shows it answered.
func agencyRequest(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	hubDID pgtype.UUID, domain orgs.OrgDomain, number contacts.ChatRequestNumber,
) (sqlc.GetHubAgencyPointerRow, bool) {
	pointer, err := pointerByDomain(r, s, hubDID, domain)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !pointer.HasRequest {
		s.Problem(r.Context(), w, hubproblem.HubChatRequestNotFoundError)
		return sqlc.GetHubAgencyPointerRow{}, false
	}
	if err != nil {
		s.InternalError(r.Context(), w, "get agency pointer", err)
		return sqlc.GetHubAgencyPointerRow{}, false
	}
	var request federationspec.AgencyPointerRequest
	if err := json.Unmarshal(pointer.Request, &request); err != nil {
		s.InternalError(r.Context(), w, "decode pointer request", err)
		return sqlc.GetHubAgencyPointerRow{}, false
	}
	if request.Direction != contacts.ToHubUser || request.RequestNumber != number {
		s.Problem(r.Context(), w, hubproblem.HubChatRequestNotFoundError)
		return sqlc.GetHubAgencyPointerRow{}, false
	}
	return pointer, true
}

// answerChatRequest sends the Hub user's answer to the agency, which is
// authoritative for the request (MKT-DAT-005), and records the confirmed
// answer on the pointer. It writes a response unless the agency answered
// with certainty.
//
//vetchium:multiple-commits sends the federation command to the agency authority, then updates the local pointer on success
func answerChatRequest(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	pointer sqlc.GetHubAgencyPointerRow, digested any,
	answer federationspec.HubChatRequestAnswerPayload,
) (federationspec.AgencyPointerRequest, bool) {
	key, ok := handlerauth.IdempotencyKey(s, w, r)
	if !ok {
		return federationspec.AgencyPointerRequest{}, false
	}
	identity, _ := middleware.HubIdentityFromContext(r.Context())
	digest, err := requestDigest(digested)
	if err != nil {
		s.InternalError(r.Context(), w, "digest request", err)
		return federationspec.AgencyPointerRequest{}, false
	}
	me, err := s.Queries.GetHubPublicProfile(r.Context(), identity.UserDID)
	if err != nil {
		s.InternalError(r.Context(), w, "read Hub profile", err)
		return federationspec.AgencyPointerRequest{}, false
	}
	answer.AgencyOrgDID = orgs.OrgDID(dbvalue.FormatUUID(pointer.AgencyOrgDid))
	answer.HubUserDID = hub.HubUserDID(dbvalue.FormatUUID(identity.UserDID))
	answer.HubUserDisplayName = common.DisplayName(me.DisplayName)
	answer.HubUserHandle = hub.HubHandle(me.Handle)
	answer.WindowSeconds = int64(s.ConversationWindow / time.Second)

	outcome, err := s.Commands.Send(r.Context(), commands.Request{
		Kind: federationspec.HubChatRequestAnswerKind,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalOrg, DID: pointer.AgencyOrgDid,
		},
		AggregateID: federationspec.ContactAggregateID(answer.AgencyOrgDID, answer.HubUserDID),
		Owner: commands.Owner{
			Type: commands.OwnerHubUser, ID: dbvalue.FormatUUID(identity.UserDID),
			CountryShardID: identity.CountryShardID,
		},
		IdempotencyKey: key,
		RequestDigest:  digest,
		Payload:        answer,
	})
	if errors.Is(err, commands.ErrIdempotencyConflict) {
		s.Problem(r.Context(), w, problem.IdempotencyKeyConflictError)
		return federationspec.AgencyPointerRequest{}, false
	}
	if err != nil {
		s.InternalError(r.Context(), w, "send hub-chat-request-answer", err)
		return federationspec.AgencyPointerRequest{}, false
	}
	switch outcome.State {
	case commands.StateSucceeded:
		var answered federationspec.AgencyPointerRequest
		if err := json.Unmarshal(outcome.Response.Body, &answered); err != nil {
			s.InternalError(r.Context(), w, "decode answered request", err)
			return federationspec.AgencyPointerRequest{}, false
		}
		stored, err := json.Marshal(answered)
		if err != nil {
			s.InternalError(r.Context(), w, "encode answered request", err)
			return federationspec.AgencyPointerRequest{}, false
		}
		// A replay, or the agency's event arriving first, finds nothing to
		// change.
		if _, err := handlerauth.Statement(r.Context(), s, identity.CountryShardID,
			func(q sqlc.Querier) (int64, error) {
				return q.SetHubAgencyPointerAnsweredRequest(r.Context(),
					sqlc.SetHubAgencyPointerAnsweredRequestParams{
						Request:      stored,
						Accepted:     answered.State == contacts.ChatRequestAccepted,
						HubUserDid:   identity.UserDID,
						AgencyOrgDid: pointer.AgencyOrgDid,
						TenantID:     s.TenantID,
					})
			}); err != nil {
			s.InternalError(r.Context(), w, "record answered request", err)
			return federationspec.AgencyPointerRequest{}, false
		}
		return answered, true
	case commands.StateFailed:
		writeRejection(s, w, r, outcome.Response)
	case commands.StatePending:
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusAccepted, operationspec.PendingOperation{
			OperationID: operationspec.OperationID(dbvalue.FormatUUID(outcome.OperationID)),
		})
	default:
		s.Problem(r.Context(), w, hubproblem.OrgUnavailableError)
	}
	return federationspec.AgencyPointerRequest{}, false
}

// AcceptChatRequest accepts an agency's request and returns the conversation
// it opens (MKT-REQ-005).
func AcceptChatRequest(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubmessages.HubAcceptChatRequestRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		identity, _ := middleware.HubIdentityFromContext(r.Context())
		pointer, ok := agencyRequest(s, w, r, identity.UserDID,
			request.AgencyDomain, request.RequestNumber)
		if !ok {
			return
		}
		answered, ok := answerChatRequest(s, w, r, pointer, request,
			federationspec.HubChatRequestAnswerPayload{
				RequestNumber: request.RequestNumber, Accept: true,
			})
		if !ok {
			return
		}

		// The pointer lacks the messages and the window instants until the
		// agency's pointer event arrives, so a live read supplies them.
		limit := int32(hubmessages.DefaultPage)
		outcome, err := s.Conversations.RelayRead(r.Context(), federationspec.MeshReadConversationRequest{
			HubUserDID:   hub.HubUserDID(dbvalue.FormatUUID(identity.UserDID)),
			AgencyOrgDID: orgs.OrgDID(dbvalue.FormatUUID(pointer.AgencyOrgDid)),
			Limit:        &limit,
		})
		if err != nil || outcome.Problem != nil || outcome.Result == nil {
			s.Problem(r.Context(), w, hubproblem.OrgUnavailableError)
			return
		}
		current, err := s.Queries.GetHubAgencyPointer(r.Context(), sqlc.GetHubAgencyPointerParams{
			HubUserDid: identity.UserDID, AgencyOrgDid: pointer.AgencyOrgDid,
		})
		if err != nil {
			s.InternalError(r.Context(), w, "get agency pointer", err)
			return
		}
		conversation, err := summary(s, detailedPointer(current))
		if err != nil {
			s.InternalError(r.Context(), w, "read pointer", err)
			return
		}
		read := outcome.Result
		latest := hubChatRequest(s, pointer.AgencyDisplayName, pointer.AgencyDomain, answered)
		conversation.HasConversation = true
		conversation.LatestRequest = &latest
		conversation.ReadOnlyReason = read.ReadOnlyReason
		conversation.AgencyMayWriteUntil = read.AgencyMayWriteUntil
		conversation.HubMayWriteUntil = read.HubMayWriteUntil
		if answered.AnsweredAt != nil && answered.AnsweredAt.After(conversation.LastActivityAt) {
			conversation.LastActivityAt = *answered.AnsweredAt
		}
		suggested := hubmessages.HubOpeningSuggestion{
			ConsumerDomain: answered.ConsumerDomain,
			OpeningNumber:  answered.OpeningNumber,
			SentAt:         answered.SentAt,
		}
		if !slices.ContainsFunc(conversation.Suggestions, func(s hubmessages.HubOpeningSuggestion) bool {
			return s.ConsumerDomain == suggested.ConsumerDomain && s.OpeningNumber == suggested.OpeningNumber
		}) {
			conversation.Suggestions = append(conversation.Suggestions, suggested)
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, hubmessages.HubConversationDetail{
			Conversation:       conversation,
			Messages:           read.Messages,
			PendingRequestNote: read.PendingRequestNote,
			NextPaginationKey:  read.NextPaginationKey,
		})
	}
}

// DeclineChatRequest declines an agency's request for its Opening or, with
// the sender scope, for one window (MKT-REQ-007).
func DeclineChatRequest(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubmessages.HubDeclineChatRequestRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		identity, _ := middleware.HubIdentityFromContext(r.Context())
		pointer, ok := agencyRequest(s, w, r, identity.UserDID,
			request.AgencyDomain, request.RequestNumber)
		if !ok {
			return
		}
		scope := request.Scope
		answered, ok := answerChatRequest(s, w, r, pointer, request,
			federationspec.HubChatRequestAnswerPayload{
				RequestNumber: request.RequestNumber, Scope: &scope,
			})
		if !ok {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, hubChatRequest(s,
			pointer.AgencyDisplayName, pointer.AgencyDomain, answered))
	}
}

// refusal answers from the pointer what the agency would refuse
// (MKT-REQ-003), so a plain refusal neither counts nor crosses the mesh.
// The agency decides the rest, an older `opening` decline included.
func (c agencyChat) refusal(opening contacts.OpeningSuggestion, now time.Time) *problem.Details {
	if c.pointer == nil {
		return nil
	}
	switch c.pointer.ReadOnlyReason.String {
	case "agency_deleted", "hub_user_deleted":
		return &hubproblem.HubConversationPartyDeletedError
	}
	switch c.state(opening, now) {
	case hubmessages.OpeningAgencyRequestSent, hubmessages.OpeningAgencyRequestReceived:
		return &hubproblem.HubChatRequestExistsError
	case hubmessages.OpeningAgencyOpen:
		return &hubproblem.HubConversationOpenError
	case hubmessages.OpeningAgencyDeclined:
		return &hubproblem.HubChatRequestBlockedError
	}
	return nil
}

// SendChatRequest asks an agency assigned to a published Opening to open a
// conversation (MKT-REQ-002, MKT-DAT-014). The send counts toward the Hub
// user's day before it leaves, so a request the agency refuses still counts
// (MKT-REQ-006); a repeat of a sent request replays it uncounted and
// unjudged.
//
//vetchium:multiple-commits counts the send before contacting the agency tenant, then records the confirmed request on the pointer
func SendChatRequest(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubmessages.HubSendChatRequestRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		identity, _ := middleware.HubIdentityFromContext(r.Context())
		agencies, ok := openingAgencies(s, w, r, openingsspec.MeshListOpeningAgenciesRequest{
			Domain: request.Domain, OpeningNumber: openingsspec.OpeningNumber(request.OpeningNumber),
		})
		if !ok {
			return
		}
		index := slices.IndexFunc(agencies, func(agency openingsspec.MeshOpeningAgency) bool {
			return agency.AgencyDomain == request.AgencyDomain
		})
		if index < 0 {
			s.Problem(r.Context(), w, hubproblem.HubAgencyNotAssignedError)
			return
		}
		agency := agencies[index]
		agencyDID, err := dbvalue.ParseUUID(string(agency.AgencyOrgDID))
		if err != nil {
			s.InternalError(r.Context(), w, "parse agency DID", err)
			return
		}
		opening := contacts.OpeningSuggestion{
			ConsumerDomain: request.Domain, OpeningNumber: request.OpeningNumber,
		}
		now := s.CurrentTime()
		hubUserDID := hub.HubUserDID(dbvalue.FormatUUID(identity.UserDID))
		aggregate := federationspec.ContactAggregateID(agency.AgencyOrgDID, hubUserDID)

		known, err := s.Commands.Known(r.Context(), federationspec.HubChatRequestKind,
			aggregate, key)
		if err != nil {
			s.InternalError(r.Context(), w, "find chat request operation", err)
			return
		}
		if !known {
			pointers, err := pointersByAgency(s, r, identity.UserDID, agencies[index:index+1])
			if err != nil {
				s.InternalError(r.Context(), w, "read agency pointer", err)
				return
			}
			var chat agencyChat
			if pointer, found := pointers[string(agency.AgencyOrgDID)]; found {
				if chat, err = newAgencyChat(&pointer); err != nil {
					s.InternalError(r.Context(), w, "read agency pointer", err)
					return
				}
			}
			if refusal := chat.refusal(opening, now); refusal != nil {
				s.Problem(r.Context(), w, *refusal)
				return
			}
			allowed, err := countChatRequestSend(r.Context(), s.DB,
				identity.CountryShardID, s.TenantID,
				identity.UserDID, key, now)
			if err != nil {
				s.InternalError(r.Context(), w, "count chat request", err)
				return
			}
			if !allowed {
				s.Problem(r.Context(), w, hubproblem.HubChatRequestLimitReachedError)
				return
			}
		}

		me, err := s.Queries.GetHubPublicProfile(r.Context(), identity.UserDID)
		if err != nil {
			s.InternalError(r.Context(), w, "read Hub profile", err)
			return
		}
		settings, err := s.Queries.GetHubUserAgencyState(r.Context(), identity.UserDID)
		if err != nil {
			s.InternalError(r.Context(), w, "read agency settings", err)
			return
		}
		digest, err := requestDigest(request)
		if err != nil {
			s.InternalError(r.Context(), w, "digest request", err)
			return
		}
		outcome, err := s.Commands.Send(r.Context(), commands.Request{
			Kind: federationspec.HubChatRequestKind,
			Authority: commands.Principal{
				Type: directoryspec.PrincipalOrg, DID: agencyDID,
			},
			AggregateID: aggregate,
			Owner: commands.Owner{
				Type: commands.OwnerHubUser, ID: dbvalue.FormatUUID(identity.UserDID),
				CountryShardID: identity.CountryShardID,
			},
			IdempotencyKey: key,
			RequestDigest:  digest,
			Payload: federationspec.HubChatRequestPayload{
				AgencyOrgDID:       agency.AgencyOrgDID,
				HubUserDID:         hubUserDID,
				HubUserDisplayName: common.DisplayName(me.DisplayName),
				HubUserHandle:      hub.HubHandle(me.Handle),
				ConsumerDomain:     request.Domain,
				OpeningNumber:      request.OpeningNumber,
				Note:               request.Note,
				WindowSeconds:      int64(s.ConversationWindow / time.Second),
				RequestsOff:        !settings.AgenciesMayMessage,
			},
		})
		if errors.Is(err, commands.ErrIdempotencyConflict) {
			s.Problem(r.Context(), w, problem.IdempotencyKeyConflictError)
			return
		}
		if err != nil {
			s.InternalError(r.Context(), w, "send hub-chat-request", err)
			return
		}
		switch outcome.State {
		case commands.StateSucceeded:
			var result federationspec.HubChatRequestResult
			if err := json.Unmarshal(outcome.Response.Body, &result); err != nil ||
				len(result.Validate()) != 0 {
				s.InternalError(r.Context(), w, "decode sent request",
					fmt.Errorf("invalid hub-chat-request result: %v", err))
				return
			}
			stored, err := json.Marshal(result.Request)
			if err != nil {
				s.InternalError(r.Context(), w, "encode sent request", err)
				return
			}
			if _, err := handlerauth.Statement(r.Context(), s, identity.CountryShardID,
				func(q sqlc.Querier) (int64, error) {
					return q.RecordHubSentChatRequest(r.Context(),
						sqlc.RecordHubSentChatRequestParams{
							HubUserDid:        identity.UserDID,
							AgencyOrgDid:      agencyDID,
							AgencyDisplayName: agency.AgencyDisplayName,
							AgencyDomain:      string(agency.AgencyDomain),
							Request:           stored, TenantID: s.TenantID,
						})
				}); err != nil {
				s.InternalError(r.Context(), w, "record sent request", err)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			s.JSON(r.Context(), w, http.StatusOK, hubChatRequest(s,
				agency.AgencyDisplayName, string(agency.AgencyDomain), result.Request))
		case commands.StateFailed:
			writeRejection(s, w, r, outcome.Response)
		case commands.StatePending:
			w.Header().Set("Cache-Control", "no-store")
			s.JSON(r.Context(), w, http.StatusAccepted, operationspec.PendingOperation{
				OperationID: operationspec.OperationID(dbvalue.FormatUUID(outcome.OperationID)),
			})
		default:
			s.Problem(r.Context(), w, hubproblem.OrgUnavailableError)
		}
	}
}

// countChatRequestSend counts a send under its idempotency key toward the
// Hub user's UTC day (MKT-REQ-006). A key counted before is not counted
// again, so a retry after a failure that left no operation behind does not
// spend the limit twice. It reports false once the day is full.
func countChatRequestSend(
	ctx context.Context, db *pgxpool.Pool, countryShardID int32,
	tenantID string, hubDID pgtype.UUID,
	key common.IdempotencyKey, now time.Time,
) (bool, error) {
	year, month, date := now.UTC().Date()
	day := pgtype.Date{Time: time.Date(year, month, date, 0, 0, 0, 0, time.UTC), Valid: true}
	tx, err := shardtx.Begin(ctx, db, countryShardID)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	counted, err := q.IncrementHubChatRequestCreations(ctx,
		sqlc.IncrementHubChatRequestCreationsParams{
			HubUserDid: hubDID, Day: day,
			MaxPerDay: hubmessages.MaxChatRequestsPerDay, TenantID: tenantID,
		})
	if err != nil {
		return false, err
	}
	if counted.CountedRows != counted.AuditRows {
		return false, fmt.Errorf("incomplete chat request count")
	}
	if counted.CountedRows != 1 {
		if err := tx.Rollback(ctx); err != nil {
			return false, err
		}
		return sqlc.New(db).HubChatRequestSendRecorded(ctx,
			sqlc.HubChatRequestSendRecordedParams{
				HubUserDid: hubDID, IdempotencyKey: string(key),
			})
	}
	recorded, err := q.RecordHubChatRequestSend(ctx, sqlc.RecordHubChatRequestSendParams{
		HubUserDid: hubDID, IdempotencyKey: string(key), Day: day,
	})
	if err != nil {
		return false, err
	}
	if recorded == 0 {
		// Counted before; the deferred rollback undoes this count.
		return true, nil
	}
	return true, tx.Commit(ctx)
}
