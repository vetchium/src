package middleware

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
)

type hubIdentityContextKey struct{}

type HubIdentity struct {
	UserDID         pgtype.UUID
	SessionID       pgtype.UUID
	AuthenticatedAt time.Time
	// CountryShardID is the number that writes of this request name.
	CountryShardID int32
}

func hubAuthentication(s *hubruntime.Server) PortalAuthentication[HubIdentity] {
	return PortalAuthentication[HubIdentity]{
		Runtime:                      s.Runtime,
		Portal:                       "hub",
		Challenge:                    hubauthn.BearerChallenge,
		AuthenticationRequired:       hubproblem.AuthenticationRequiredError,
		RecentAuthenticationRequired: hubproblem.RecentAuthenticationRequiredError,
		Authenticate: func(
			ctx context.Context, tokenHash []byte,
		) (HubIdentity, error) {
			session, err := s.Queries.AuthenticateHubSession(ctx, tokenHash)
			if err != nil {
				return HubIdentity{}, err
			}
			return HubIdentity{
				UserDID:         session.HubUserDid,
				SessionID:       session.HubSessionID,
				AuthenticatedAt: session.AuthenticatedAt.Time,
				CountryShardID:  session.CountryShardID,
			}, nil
		},
		AuthenticatedAt: func(identity HubIdentity) time.Time {
			return identity.AuthenticatedAt
		},
		Store: func(
			ctx context.Context, identity HubIdentity,
		) context.Context {
			return context.WithValue(ctx, hubIdentityContextKey{}, identity)
		},
		Load: HubIdentityFromContext,
		Now:  s.CurrentTime,
	}
}

func HubAuth(s *hubruntime.Server) func(http.Handler) http.Handler {
	return hubAuthentication(s).Session()
}

func RequireRecentHubAuthentication(
	s *hubruntime.Server, maximumAge time.Duration,
) func(http.Handler) http.Handler {
	return hubAuthentication(s).RequireRecentAuthentication(maximumAge)
}

func HubIdentityFromContext(ctx context.Context) (HubIdentity, bool) {
	identity, ok := ctx.Value(hubIdentityContextKey{}).(HubIdentity)
	return identity, ok
}
