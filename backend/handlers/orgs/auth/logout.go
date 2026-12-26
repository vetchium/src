package auth

import (
	"net/http"
	"strings"

	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/handlerauth"
	orgsruntime "backend/internal/orgs"
)

func Logout(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bearer := strings.Fields(r.Header.Get("Authorization"))
		if len(bearer) == 2 && strings.EqualFold(bearer[0], "Bearer") {
			tokenHash := credentials.TokenHash(bearer[1])
			number, err := handlerauth.ShardOrZero(
				s.Queries.GetOrgSessionShard(r.Context(), tokenHash),
			)
			if err != nil {
				s.InternalError(r.Context(), w, "find Org session", err)
				return
			}
			err = handlerauth.Exec(r.Context(), s, number,
				func(q sqlc.Querier) error {
					return q.DeleteOrgSessionByTokenHash(r.Context(),
						sqlc.DeleteOrgSessionByTokenHashParams{
							SessionTokenHash: tokenHash,
							TenantID:         s.TenantID,
						})
				})
			if err != nil {
				s.InternalError(r.Context(), w, "delete Org session", err)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		s.Empty(r.Context(), w, http.StatusNoContent)
	}
}
