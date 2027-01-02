// Package moderation serves an administrator's reads of moderation cases and
// opens a case for an item or account that nobody reported
// (agent-guides/moderation.md, Cases).
package moderation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"
	hubspec "github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/problem"
	adminproblem "github.com/vetchium/src/typespec/problem/admin"

	adminruntime "backend/internal/admin"
	adminauthn "backend/internal/admin/auth"
	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/middleware"
)

const (
	casesPaginationPurpose   = "admin-list-moderation-cases-v1"
	reportsPaginationPurpose = "admin-get-moderation-case-v1"
)

type casesCursor struct {
	AfterLastActivityAt time.Time `json:"after_last_activity_at"`
	AfterCaseID         string    `json:"after_case_id"`
	FiltersHash         string    `json:"filters_hash"`
}

type reportsCursor struct {
	CaseID         string    `json:"case_id"`
	AfterCreatedAt time.Time `json:"after_created_at"`
	AfterReportID  string    `json:"after_report_id"`
}

// ListCases serves list-moderation-cases (MOD-CAS-001).
func ListCases(s *adminruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request moderationspec.ListModerationCasesRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		filtersHash, err := casesFiltersHash(request)
		if err != nil {
			s.InternalError(r.Context(), w, "hash moderation case filters", err)
			return
		}
		limit := int(request.EffectiveLimit())
		params := sqlc.ListModerationCasesParams{PageLimit: int32(limit) + 1}
		if request.State != nil {
			params.State = dbvalue.Text(string(*request.State))
		}
		if request.TargetType != nil {
			params.TargetType = dbvalue.Text(string(*request.TargetType))
		}
		if request.ReasonCode != nil {
			params.ReasonCode = dbvalue.Text(string(*request.ReasonCode))
		}
		if request.Status != nil {
			params.Status = dbvalue.Text(string(*request.Status))
		}
		if request.PaginationKey != nil {
			var cursor casesCursor
			if !readCursor(s, casesPaginationPurpose,
				*request.PaginationKey, &cursor) ||
				cursor.FiltersHash != filtersHash ||
				cursor.AfterLastActivityAt.IsZero() {
				s.Problem(r.Context(), w, problem.InvalidPaginationKeyError)
				return
			}
			caseID, err := dbvalue.ParseUUID(cursor.AfterCaseID)
			if err != nil {
				s.Problem(r.Context(), w, problem.InvalidPaginationKeyError)
				return
			}
			params.AfterLastActivityAt = dbvalue.Timestamp(cursor.AfterLastActivityAt)
			params.AfterCaseID = caseID
		}
		rows, err := s.Queries.ListModerationCases(r.Context(), params)
		if err != nil {
			s.InternalError(r.Context(), w, "list moderation cases", err)
			return
		}
		hasMore := len(rows) > limit
		if hasMore {
			rows = rows[:limit]
		}
		caseRows := make([]caseRow, len(rows))
		for i, row := range rows {
			caseRows[i] = caseRow{
				id: row.CaseID, targetType: row.TargetType,
				targetKey: row.TargetKey, ownerDID: row.OwnerDid,
				status: row.Status, state: row.State, version: row.Version,
				openReports: row.OpenReports, totalReports: row.TotalReports,
				reasonCodes: row.ReasonCodes, createdAt: row.CreatedAt,
				lastActivityAt: row.LastActivityAt,
			}
		}
		cases, err := moderationCases(r.Context(), s.Queries, caseRows)
		if err != nil {
			s.InternalError(r.Context(), w, "read moderation cases", err)
			return
		}
		response := moderationspec.ListModerationCasesResponse{Cases: cases}
		if hasMore {
			last := rows[len(rows)-1]
			response.NextPaginationKey, err = signCursor(s, casesPaginationPurpose,
				casesCursor{
					AfterLastActivityAt: last.LastActivityAt.Time.UTC(),
					AfterCaseID:         dbvalue.FormatUUID(last.CaseID),
					FiltersHash:         filtersHash,
				})
			if err != nil {
				s.InternalError(r.Context(), w, "encode pagination key", err)
				return
			}
		}
		s.JSON(r.Context(), w, http.StatusOK, response)
	}
}

// CountCases serves count-moderation-cases (MOD-CAS-003).
func CountCases(s *adminruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request moderationspec.CountModerationCasesRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		rows, err := s.Queries.CountOpenModerationCases(r.Context())
		if err != nil {
			s.InternalError(r.Context(), w, "count moderation cases", err)
			return
		}
		var response moderationspec.CountModerationCasesResponse
		byType := map[common.ModerationTargetType]*int32{
			common.ModerationTargetPost:    &response.Post,
			common.ModerationTargetReply:   &response.Reply,
			common.ModerationTargetArticle: &response.Article,
			common.ModerationTargetOpening: &response.Opening,
			common.ModerationTargetHubUser: &response.HubUser,
			common.ModerationTargetOrg:     &response.Org,
		}
		for _, row := range rows {
			if count, ok := byType[common.ModerationTargetType(row.TargetType)]; ok {
				*count = int32(row.Cases)
				response.Total += int32(row.Cases)
			}
		}
		s.JSON(r.Context(), w, http.StatusOK, response)
	}
}

// GetCase serves get-moderation-case (MOD-CAS-004).
func GetCase(s *adminruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		identity, ok := middleware.AdminIdentityFromContext(r.Context())
		if !ok {
			s.AuthenticationProblem(r.Context(), w,
				adminproblem.AdminAuthenticationRequiredError,
				adminauthn.BearerChallenge)
			return
		}
		var request moderationspec.GetModerationCaseRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		caseID, err := dbvalue.ParseUUID(string(request.CaseID))
		if err != nil {
			s.InternalError(r.Context(), w, "parse moderation case ID", err)
			return
		}
		limit := int(request.EffectiveLimit())
		params := sqlc.ListModerationReportsParams{
			CaseID: caseID, PageLimit: int32(limit) + 1,
		}
		if request.PaginationKey != nil {
			var cursor reportsCursor
			if !readCursor(s, reportsPaginationPurpose,
				*request.PaginationKey, &cursor) ||
				cursor.CaseID != dbvalue.FormatUUID(caseID) ||
				cursor.AfterCreatedAt.IsZero() {
				s.Problem(r.Context(), w, problem.InvalidPaginationKeyError)
				return
			}
			reportID, err := dbvalue.ParseUUID(cursor.AfterReportID)
			if err != nil {
				s.Problem(r.Context(), w, problem.InvalidPaginationKeyError)
				return
			}
			params.AfterCreatedAt = dbvalue.Timestamp(cursor.AfterCreatedAt)
			params.AfterReportID = reportID
		}

		row, err := readCaseRow(r.Context(), s.Queries, caseID)
		if errors.Is(err, pgx.ErrNoRows) {
			s.Problem(r.Context(), w, adminproblem.ModerationCaseNotFoundError)
			return
		}
		if err != nil {
			s.InternalError(r.Context(), w, "read moderation case", err)
			return
		}
		cases, err := moderationCases(r.Context(), s.Queries, []caseRow{row})
		if err != nil {
			s.InternalError(r.Context(), w, "read moderation case", err)
			return
		}
		response := moderationspec.GetModerationCaseResponse{ModerationCase: cases[0]}

		stored := contentGone
		if isAccount(row.targetType) {
			response.Account, err = readAccount(r.Context(), s, row)
		} else {
			var view contentView
			view, err = readContent(r.Context(), s, row)
			response.Content, stored = &view.content, view.stored
		}
		if err != nil {
			s.InternalError(r.Context(), w, "read moderation target", err)
			return
		}
		response.AllowedActions = allowedActions(row, stored, identity.Permissions)

		response.Decisions, err = decisions(r.Context(), s.Queries, caseID)
		if err != nil {
			s.InternalError(r.Context(), w, "list moderation decisions", err)
			return
		}
		reports, err := s.Queries.ListModerationReports(r.Context(), params)
		if err != nil {
			s.InternalError(r.Context(), w, "list moderation reports", err)
			return
		}
		hasMore := len(reports) > limit
		if hasMore {
			reports = reports[:limit]
		}
		response.Reports = make([]moderationspec.ModerationReport, len(reports))
		for i, report := range reports {
			response.Reports[i] = moderationReport(report)
		}
		if hasMore {
			last := reports[len(reports)-1]
			response.NextPaginationKey, err = signCursor(s, reportsPaginationPurpose,
				reportsCursor{
					CaseID:         dbvalue.FormatUUID(caseID),
					AfterCreatedAt: last.CreatedAt.Time.UTC(),
					AfterReportID:  dbvalue.FormatUUID(last.ReportID),
				})
			if err != nil {
				s.InternalError(r.Context(), w, "encode pagination key", err)
				return
			}
		}
		s.JSON(r.Context(), w, http.StatusOK, response)
	}
}

func moderationReport(row sqlc.ListModerationReportsRow) moderationspec.ModerationReport {
	report := moderationspec.ModerationReport{
		ReportID:       dbvalue.FormatUUID(row.ReportID),
		ReasonCode:     common.ModerationReasonCode(row.ReasonCode),
		ReporterHandle: hubspec.HubHandle(row.ReporterHandle),
		State:          moderationspec.ReportState(row.State),
		CreatedAt:      row.CreatedAt.Time.UTC(),
	}
	if row.Note.Valid {
		note := common.ModerationReportNote(row.Note.String)
		report.Note = &note
	}
	return report
}

func casesFiltersHash(
	request moderationspec.ListModerationCasesRequest,
) (string, error) {
	request.Limit, request.PaginationKey = nil, nil
	payload, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	digest := credentials.CanonicalDigest(payload)
	return base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

func signCursor(
	s *adminruntime.Server, purpose string, cursor any,
) (*common.PaginationKey, error) {
	payload, err := json.Marshal(cursor)
	if err != nil {
		return nil, err
	}
	key := common.PaginationKey(credentials.SignValue(
		s.CredentialSubkey("pagination"), purpose, payload))
	return &key, nil
}

func readCursor(
	s *adminruntime.Server, purpose string, key common.PaginationKey, cursor any,
) bool {
	payload, ok := credentials.VerifySignedValue(
		s.CredentialSubkey("pagination"), purpose, string(key))
	return ok && json.Unmarshal(payload, cursor) == nil
}

// readCaseRow gives pgx.ErrNoRows for a case that does not exist.
func readCaseRow(
	ctx context.Context, q sqlc.Querier, caseID pgtype.UUID,
) (caseRow, error) {
	row, err := q.GetModerationCase(ctx, caseID)
	if err != nil {
		return caseRow{}, err
	}
	return caseRow{
		id: row.CaseID, targetType: row.TargetType, targetKey: row.TargetKey,
		ownerDID: row.OwnerDid, status: row.Status, state: row.State,
		version: row.Version, openReports: row.OpenReports,
		totalReports: row.TotalReports, reasonCodes: row.ReasonCodes,
		createdAt: row.CreatedAt, lastActivityAt: row.LastActivityAt,
	}, nil
}

func decisions(
	ctx context.Context, q sqlc.Querier, caseID pgtype.UUID,
) ([]moderationspec.ModerationDecision, error) {
	rows, err := q.ListModerationDecisions(ctx, caseID)
	if err != nil {
		return nil, err
	}
	result := make([]moderationspec.ModerationDecision, len(rows))
	for i, row := range rows {
		decision := moderationspec.ModerationDecision{
			DecisionID:     dbvalue.FormatUUID(row.DecisionID),
			Action:         moderationspec.Action(row.Action),
			Notify:         row.Notify,
			DecidedByEmail: common.EmailAddress(row.DecidedByEmail),
			DecidedAt:      row.DecidedAt.Time.UTC(),
		}
		if row.ReasonCode.Valid {
			code := common.ModerationReasonCode(row.ReasonCode.String)
			decision.ReasonCode = &code
		}
		if row.AuthorText.Valid {
			text := common.ModerationAuthorText(row.AuthorText.String)
			decision.AuthorText = &text
		}
		if row.InternalNote.Valid {
			note := common.ModerationInternalNote(row.InternalNote.String)
			decision.InternalNote = &note
		}
		result[i] = decision
	}
	return result, nil
}
