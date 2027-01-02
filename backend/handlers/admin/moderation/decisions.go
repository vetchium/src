package moderation

import (
	"errors"
	"net/http"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"
	adminproblem "github.com/vetchium/src/typespec/problem/admin"

	adminruntime "backend/internal/admin"
	adminauthn "backend/internal/admin/auth"
	"backend/internal/apiserver"
	"backend/internal/dbvalue"
	"backend/internal/middleware"
	"backend/internal/moderation"
)

// DismissReports serves dismiss-moderation-reports.
func DismissReports(s *adminruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request moderationspec.DismissModerationReportsRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		decide(s, w, r, request.CaseID, moderation.Decision{
			Action:  moderationspec.ActionDismissReports,
			Version: request.Version, InternalNote: request.InternalNote,
		})
	}
}

// HideContent serves hide-content.
func HideContent(s *adminruntime.Server) http.HandlerFunc {
	return reasoned(s, moderationspec.ActionHide)
}

// DeleteContent serves delete-content (MOD-DEC-004).
func DeleteContent(s *adminruntime.Server) http.HandlerFunc {
	return reasoned(s, moderationspec.ActionDelete)
}

// SuspendAccount serves suspend-account.
func SuspendAccount(s *adminruntime.Server) http.HandlerFunc {
	return reasoned(s, moderationspec.ActionSuspend)
}

// RestoreContent serves restore-content.
func RestoreContent(s *adminruntime.Server) http.HandlerFunc {
	return reversal(s, moderationspec.ActionRestore)
}

// ReinstateAccount serves reinstate-account.
func ReinstateAccount(s *adminruntime.Server) http.HandlerFunc {
	return reversal(s, moderationspec.ActionReinstate)
}

// reversal serves an action that names no reason (MOD-DEC-002).
func reversal(
	s *adminruntime.Server, action moderationspec.Action,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request moderationspec.ModerationReversalRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		decide(s, w, r, request.CaseID, moderation.Decision{
			Action: action, Version: request.Version,
			InternalNote: request.InternalNote, Notify: request.Notify,
		})
	}
}

// reasoned serves an action that names a reason (MOD-DEC-002).
func reasoned(
	s *adminruntime.Server, action moderationspec.Action,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request moderationspec.ModerationDecisionRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		var reason *common.ModerationReasonCode
		if request.ReasonCode != "" {
			reason = &request.ReasonCode
		}
		decide(s, w, r, request.CaseID, moderation.Decision{
			Action: action, Version: request.Version, ReasonCode: reason,
			AuthorText:   request.AuthorText,
			InternalNote: request.InternalNote, Notify: request.Notify,
		})
	}
}

// decide fills in who acts and answers the decision's outcome.
func decide(
	s *adminruntime.Server, w http.ResponseWriter, r *http.Request,
	id moderationspec.ModerationCaseID, decision moderation.Decision,
) {
	identity, ok := middleware.AdminIdentityFromContext(r.Context())
	if !ok {
		s.AuthenticationProblem(r.Context(), w,
			adminproblem.AdminAuthenticationRequiredError,
			adminauthn.BearerChallenge)
		return
	}
	caseID, err := dbvalue.ParseUUID(string(id))
	if err != nil {
		s.InternalError(r.Context(), w, "parse moderation case ID", err)
		return
	}
	decision.CaseID = caseID
	decision.AdminUserID = identity.UserID
	decision.Permissions = identity.Permissions
	decision.TenantID = s.TenantID
	err = moderation.Decide(r.Context(), s.DB, s.Queries, decision)
	switch {
	case errors.Is(err, moderation.ErrCaseNotFound):
		s.Problem(r.Context(), w, adminproblem.ModerationCaseNotFoundError)
	case errors.Is(err, moderation.ErrVersionConflict):
		s.Problem(r.Context(), w,
			adminproblem.ModerationCaseVersionConflictError)
	case errors.Is(err, moderation.ErrStateConflict):
		s.Problem(r.Context(), w, adminproblem.ModerationStateConflictError)
	case errors.Is(err, moderation.ErrPermissionRequired):
		s.Problem(r.Context(), w, adminproblem.AdminPermissionRequiredError)
	case err != nil:
		s.InternalError(r.Context(), w, "decide moderation case", err)
	default:
		w.Header().Set("Cache-Control", "no-store")
		s.Empty(r.Context(), w, http.StatusNoContent)
	}
}
