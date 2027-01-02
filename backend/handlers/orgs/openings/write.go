package openings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vetchium/src/typespec/orgs/openings"
	"github.com/vetchium/src/typespec/problem"
	orgsproblem "github.com/vetchium/src/typespec/problem/orgs"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	"backend/internal/middleware"
	orgsruntime "backend/internal/orgs"
)

// changeFailure picks the refusal after a guarded write changed nothing.
// Version, a pending request, and state outrank an invalid request field, as
// for pipeline stages: a stale caller names question ids another edit removed.
func changeFailure(q *sqlc.Queries, r *http.Request, identity middleware.OrgIdentity, number openings.OpeningNumber, version openings.OpeningVersion, pendingContentOnly bool, invalid ...problem.Body) (handlerauth.Result[openings.OrgOpening], *handlerauth.Problem, error) {
	state, err := q.GetOrgOpeningChangeState(r.Context(), sqlc.GetOrgOpeningChangeStateParams{
		OrgDid: identity.OrgDID, OpeningNumber: int32(number),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return handlerauth.Failure[openings.OrgOpening](orgsproblem.OpeningNotFoundError)
	}
	if err != nil {
		return handlerauth.Result[openings.OrgOpening]{}, nil, err
	}
	if state.Frozen {
		return handlerauth.Failure[openings.OrgOpening](orgsproblem.OpeningHiddenError)
	}
	if state.Version != int32(version) {
		return handlerauth.Failure[openings.OrgOpening](orgsproblem.OpeningVersionConflictError)
	}
	if (!pendingContentOnly && state.HasPendingRequest) || (pendingContentOnly && state.HasPendingContentRequest) {
		return handlerauth.Failure[openings.OrgOpening](orgsproblem.OpeningRequestPendingError)
	}
	editable := state.OpeningState == sqlc.VetchiumOrgOpeningStateDraft ||
		state.OpeningState == sqlc.VetchiumOrgOpeningStatePublished ||
		state.OpeningState == sqlc.VetchiumOrgOpeningStatePaused
	if editable && len(invalid) > 0 {
		return handlerauth.Failure[openings.OrgOpening](invalid[0])
	}
	return handlerauth.Failure[openings.OrgOpening](orgsproblem.OpeningStateConflictError)
}

func SaveOpeningWorkingCopy(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request openings.SaveOpeningWorkingCopyRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		identity, _ := middleware.OrgIdentityFromContext(r.Context())
		now := s.CurrentTime()
		type result = handlerauth.Result[openings.OrgOpening]
		handlerauth.RunIdempotent(s, w, r, identity.CountryShardID, "orgs:save-opening-working-copy",
			dbvalue.FormatUUID(identity.UserID), key, request, now.Add(24*time.Hour),
			func(q *sqlc.Queries) (result, *handlerauth.Problem, error) {
				withIDs, newQuestionIDs, err := withQuestionIDs(*request.Content, now)
				if err != nil {
					return result{}, nil, err
				}
				content, err := json.Marshal(withIDs)
				if err != nil {
					return result{}, nil, err
				}
				historyID, err := dbvalue.NewUUIDv7(now)
				if err != nil {
					return result{}, nil, err
				}
				row, err := q.SaveOrgOpeningWorkingCopy(r.Context(), sqlc.SaveOrgOpeningWorkingCopyParams{
					Content: content, NewQuestionIds: newQuestionIDs, OrgDid: identity.OrgDID,
					OpeningNumber: int32(request.OpeningNumber), Version: int32(request.Version),
					ActorID: identity.UserID, HistoryID: historyID, TenantID: s.TenantID,
					IdempotencyKey: dbvalue.Text(string(key)),
				})
				if err != nil {
					return result{}, nil, err
				}
				if row.Version == 0 {
					var invalid []problem.Body
					questions, err := unknownQuestions(row.UnknownQuestionPositions)
					if err != nil {
						return result{}, nil, err
					}
					if questions != nil {
						invalid = append(invalid, *questions)
					}
					tags, err := unknownTags(row.UnknownTagOids)
					if err != nil {
						return result{}, nil, err
					}
					if tags != nil {
						invalid = append(invalid, *tags)
					}
					return changeFailure(q, r, identity, request.OpeningNumber, request.Version, true, invalid...)
				}
				if row.SavedRows != 1 || row.HistoryRows != 1 || row.AuditRows != 1 {
					return result{}, nil, fmt.Errorf("incomplete Opening working copy save")
				}
				updated, err := loadOpening(r.Context(), q, identity, request.OpeningNumber)
				if err != nil {
					return result{}, nil, err
				}
				return result{Status: http.StatusOK, Body: updated}, nil, nil
			})
	}
}

func DiscardOpeningWorkingCopy(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request openings.DiscardOpeningWorkingCopyRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		identity, _ := middleware.OrgIdentityFromContext(r.Context())
		now := s.CurrentTime()
		type result = handlerauth.Result[openings.OrgOpening]
		handlerauth.RunIdempotent(s, w, r, identity.CountryShardID, "orgs:discard-opening-working-copy",
			dbvalue.FormatUUID(identity.UserID), key, request, now.Add(24*time.Hour),
			func(q *sqlc.Queries) (result, *handlerauth.Problem, error) {
				historyID, err := dbvalue.NewUUIDv7(now)
				if err != nil {
					return result{}, nil, err
				}
				row, err := q.DiscardOrgOpeningWorkingCopy(r.Context(), sqlc.DiscardOrgOpeningWorkingCopyParams{
					OrgDid: identity.OrgDID, OpeningNumber: int32(request.OpeningNumber),
					Version: int32(request.Version), HistoryID: historyID,
					ActorID: identity.UserID, TenantID: s.TenantID,
					IdempotencyKey: dbvalue.Text(string(key)),
				})
				if err != nil {
					return result{}, nil, err
				}
				if row.Version == 0 {
					return changeFailure(q, r, identity, request.OpeningNumber, request.Version, true)
				}
				if row.RemovedRows != 1 || row.HistoryRows != 1 || row.AuditRows != 1 {
					return result{}, nil, fmt.Errorf("incomplete Opening working copy discard")
				}
				updated, err := loadOpening(r.Context(), q, identity, request.OpeningNumber)
				if err != nil {
					return result{}, nil, err
				}
				return result{Status: http.StatusOK, Body: updated}, nil, nil
			})
	}
}

func DiscardOpening(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request openings.DiscardOpeningRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		identity, _ := middleware.OrgIdentityFromContext(r.Context())
		now := s.CurrentTime()
		type result = handlerauth.Result[openings.OrgOpening]
		handlerauth.RunIdempotent(s, w, r, identity.CountryShardID, "orgs:discard-opening",
			dbvalue.FormatUUID(identity.UserID), key, request, now.Add(24*time.Hour),
			func(q *sqlc.Queries) (result, *handlerauth.Problem, error) {
				historyID, err := dbvalue.NewUUIDv7(now)
				if err != nil {
					return result{}, nil, err
				}
				row, err := q.DiscardOrgOpening(r.Context(), sqlc.DiscardOrgOpeningParams{
					OrgDid: identity.OrgDID, OpeningNumber: int32(request.OpeningNumber),
					Version: int32(request.Version), HistoryID: historyID,
					ActorID: identity.UserID, TenantID: s.TenantID,
					IdempotencyKey: dbvalue.Text(string(key)),
				})
				if err != nil {
					return result{}, nil, err
				}
				if row.Version == 0 {
					return changeFailure(q, r, identity, request.OpeningNumber, request.Version, false)
				}
				if row.HistoryRows != 1 || row.AuditRows != 1 {
					return result{}, nil, fmt.Errorf("incomplete Opening discard")
				}
				updated, err := loadOpening(r.Context(), q, identity, request.OpeningNumber)
				if err != nil {
					return result{}, nil, err
				}
				return result{Status: http.StatusOK, Body: updated}, nil, nil
			})
	}
}

func SetOpeningTeam(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request openings.SetOpeningTeamRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		identity, _ := middleware.OrgIdentityFromContext(r.Context())
		now := s.CurrentTime()
		type result = handlerauth.Result[openings.OrgOpening]
		handlerauth.RunIdempotent(s, w, r, identity.CountryShardID, "orgs:set-opening-team",
			dbvalue.FormatUUID(identity.UserID), key, request, now.Add(24*time.Hour),
			func(q *sqlc.Queries) (result, *handlerauth.Problem, error) {
				historyID, err := dbvalue.NewUUIDv7(now)
				if err != nil {
					return result{}, nil, err
				}
				team := make([]string, len(request.TeamMemberEmails))
				for index, email := range request.TeamMemberEmails {
					team[index] = string(email)
				}
				row, err := q.SetOrgOpeningTeam(r.Context(), sqlc.SetOrgOpeningTeamParams{
					OrgDid: identity.OrgDID, OpeningNumber: int32(request.OpeningNumber),
					Version: int32(request.Version), HiringManagerEmail: optionalEmail(request.HiringManagerEmail),
					RecruiterEmail: optionalEmail(request.RecruiterEmail), TeamMemberEmails: team,
					InternalNotes: dbvalue.NullText(request.InternalNotes),
					HistoryID:     historyID, ActorID: identity.UserID, TenantID: s.TenantID,
					IdempotencyKey: dbvalue.Text(string(key)),
				})
				if err != nil {
					return result{}, nil, err
				}
				var invalid []string
				if err := json.Unmarshal(row.InvalidAddresses, &invalid); err != nil {
					return result{}, nil, fmt.Errorf("decode invalid hiring team: %w", err)
				}
				if len(invalid) > 0 {
					state, err := q.GetOrgOpeningChangeState(r.Context(), sqlc.GetOrgOpeningChangeStateParams{
						OrgDid: identity.OrgDID, OpeningNumber: int32(request.OpeningNumber),
					})
					if errors.Is(err, pgx.ErrNoRows) {
						return handlerauth.Failure[openings.OrgOpening](orgsproblem.OpeningNotFoundError)
					}
					if err != nil {
						return result{}, nil, err
					}
					if state.Frozen {
						return handlerauth.Failure[openings.OrgOpening](orgsproblem.OpeningHiddenError)
					}
					if state.Version != int32(request.Version) {
						return handlerauth.Failure[openings.OrgOpening](orgsproblem.OpeningVersionConflictError)
					}
					if state.OpeningState != sqlc.VetchiumOrgOpeningStateDraft &&
						state.OpeningState != sqlc.VetchiumOrgOpeningStatePublished &&
						state.OpeningState != sqlc.VetchiumOrgOpeningStatePaused {
						return handlerauth.Failure[openings.OrgOpening](orgsproblem.OpeningStateConflictError)
					}
					return handlerauth.Failure[openings.OrgOpening](orgsproblem.OpeningHiringTeamInvalidError(invalid))
				}
				if row.Version == 0 {
					return changeFailure(q, r, identity, request.OpeningNumber, request.Version, false)
				}
				if row.HistoryRows != 1 || row.AuditRows != 1 {
					return result{}, nil, fmt.Errorf("incomplete Opening team change")
				}
				updated, err := loadOpening(r.Context(), q, identity, request.OpeningNumber)
				if err != nil {
					return result{}, nil, err
				}
				return result{Status: http.StatusOK, Body: updated}, nil, nil
			})
	}
}
