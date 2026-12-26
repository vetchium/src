package auth

import (
	"net/http"
	"strings"

	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
)

func Logout(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bearer := strings.Fields(r.Header.Get("Authorization"))
		if len(bearer) == 2 &&
			strings.EqualFold(bearer[0], "Bearer") {
			tokenHash := credentials.TokenHash(bearer[1])
			number, err := handlerauth.ShardOrZero(
				s.Queries.GetHubSessionShard(r.Context(), tokenHash),
			)
			if err != nil {
				s.InternalError(r.Context(), w, "find Hub session", err)
				return
			}
			err = handlerauth.Exec(r.Context(), s, number,
				func(q sqlc.Querier) error {
					return q.DeleteHubSessionByTokenHash(r.Context(),
						sqlc.DeleteHubSessionByTokenHashParams{
							SessionTokenHash: tokenHash,
							TenantID:         s.TenantID,
						})
				})
			if err != nil {
				s.InternalError(r.Context(), w, "delete Hub session", err)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		s.Empty(r.Context(), w, http.StatusNoContent)
	}
}
