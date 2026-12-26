package users

import (
	"net/http"

	"github.com/vetchium/src/typespec/admin/users"
	adminproblem "github.com/vetchium/src/typespec/problem/admin"

	adminruntime "backend/internal/admin"
	adminauthn "backend/internal/admin/auth"
	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/handlerauth"
	"backend/internal/middleware"
)

func SetPreferredLanguage(s *adminruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request users.SetPreferredLanguageRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		identity, _ := middleware.AdminIdentityFromContext(r.Context())
		_, err := handlerauth.Statement(r.Context(), s, 0,
			func(q sqlc.Querier) (int64, error) {
				return q.SetAdminPreferredLanguage(r.Context(), sqlc.SetAdminPreferredLanguageParams{
					AdminUserID:       identity.UserID,
					PreferredLanguage: string(request.PreferredLanguage),
					TenantID:          s.TenantID,
				})
			})
		if err != nil {
			s.InternalError(r.Context(), w, "set preferred language", err)
			return
		}
		s.Empty(r.Context(), w, http.StatusNoContent)
	}
}

func SetDisplayName(s *adminruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request users.SetDisplayNameRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		identity, _ := middleware.AdminIdentityFromContext(r.Context())
		updated, err := handlerauth.Statement(r.Context(), s, 0,
			func(q sqlc.Querier) (int64, error) {
				return q.SetAdminDisplayName(r.Context(), sqlc.SetAdminDisplayNameParams{
					TargetAdminUserID: identity.UserID,
					DisplayName:       string(request.DisplayName),
					TenantID:          s.TenantID,
				})
			})
		if err != nil {
			s.InternalError(r.Context(), w, "set admin display name", err)
			return
		}
		if updated == 0 {
			s.AuthenticationProblem(
				r.Context(), w,
				adminproblem.AdminAuthenticationRequiredError,
				adminauthn.BearerChallenge,
			)
			return
		}
		s.Empty(r.Context(), w, http.StatusNoContent)
	}
}
