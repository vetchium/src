package auth

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/hub/auth"
	problem "github.com/vetchium/src/typespec/problem/hub"

	"golang.org/x/crypto/bcrypt"

	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/middleware"
)

const loginChallengeTTL = 5 * time.Minute

func Login(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request auth.LoginRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		user, err := s.Queries.GetHubUserForLogin(
			r.Context(), string(request.EmailAddress),
		)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				credentials.CompareUnknownPassword(string(request.Password))
				s.AuthenticationProblem(
					r.Context(), w, problem.InvalidCredentialsError,
					hubauthn.LoginChallenge,
				)
				return
			}
			s.InternalError(r.Context(), w, "get Hub user for login", err)
			return
		}
		if err := credentials.ComparePassword(
			user.PasswordHash, string(request.Password),
		); err != nil {
			if !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
				s.InternalError(r.Context(), w, "compare Hub password", err)
				return
			}
			s.AuthenticationProblem(
				r.Context(), w, problem.InvalidCredentialsError,
				hubauthn.LoginChallenge,
			)
			return
		}
		// Only now, after the correct password, may the answer differ
		// (MOD-USR-002).
		if user.HubUserState != sqlc.VetchiumHubUserStateActive {
			refuseDisabled(s, w, r, user)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if user.TotpEnabled {
			loginWithTOTP(s, w, r, user, request.EffectiveRememberMe())
			return
		}
		loginWithoutTOTP(s, w, r, user, request.EffectiveRememberMe())
	}
}

// refuseDisabled answers a user who may not sign in, with the reason of an
// administrator's suspension when one is recorded (MOD-USR-002).
func refuseDisabled(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	user sqlc.GetHubUserForLoginRow,
) {
	suspension, err := s.Queries.GetHubUserSuspension(
		r.Context(), dbvalue.FormatUUID(user.HubUserDid))
	if errors.Is(err, pgx.ErrNoRows) {
		s.Problem(r.Context(), w, problem.HubUserDisabledError)
		return
	}
	if err != nil {
		s.InternalError(r.Context(), w, "get Hub user suspension", err)
		return
	}
	details := problem.HubUserDisabledDetails{
		Details: problem.HubUserDisabledError,
	}
	if suspension.ReasonCode.Valid {
		code := common.ModerationReasonCode(suspension.ReasonCode.String)
		details.ReasonCode = &code
	}
	if suspension.AuthorText.Valid {
		text := common.ModerationAuthorText(suspension.AuthorText.String)
		details.AuthorText = &text
	}
	s.Problem(r.Context(), w, details)
}

func loginWithoutTOTP(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	user sqlc.GetHubUserForLoginRow, remembered bool,
) {
	token, tokenHash, err := credentials.NewToken()
	if err != nil {
		s.InternalError(r.Context(), w, "generate Hub session token", err)
		return
	}
	expiresAt := s.CurrentTime().Add(s.SessionDuration(remembered))
	session, err := handlerauth.Statement(r.Context(), s, user.CountryShardID,
		func(q sqlc.Querier) (sqlc.CreateHubSessionRow, error) {
			return q.CreateHubSession(r.Context(), sqlc.CreateHubSessionParams{
				HubUserDid:           user.HubUserDid,
				VerifiedPasswordHash: user.PasswordHash,
				SessionTokenHash:     tokenHash,
				ExpiresAt:            dbvalue.Timestamp(expiresAt),
				Remembered:           remembered,
				TenantID:             s.TenantID,
			})
		})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			s.AuthenticationProblem(
				r.Context(), w, problem.InvalidCredentialsError,
				hubauthn.LoginChallenge,
			)
			return
		}
		s.InternalError(r.Context(), w, "create Hub session", err)
		return
	}
	if session.ExpiresAt.Valid {
		expiresAt = session.ExpiresAt.Time
	}
	s.JSON(r.Context(), w, http.StatusOK, auth.LoginAuthenticatedResponse{
		AuthenticationState: auth.AuthenticationStateAuthenticated,
		AuthenticatedSessionResponse: authenticatedSessionResponse(
			token, expiresAt, user.Handle,
			user.PreferredLanguage, user.ResidentCountry,
		),
	})
}

func loginWithTOTP(
	s *hubruntime.Server, w http.ResponseWriter, r *http.Request,
	user sqlc.GetHubUserForLoginRow, remembered bool,
) {
	token, tokenHash, err := credentials.NewToken()
	if err != nil {
		s.InternalError(r.Context(), w, "generate Hub login challenge", err)
		return
	}
	expiresAt := s.CurrentTime().Add(loginChallengeTTL)
	challenge, err := handlerauth.WithCredentialLock(
		s, r, user.CountryShardID, hubCredentialLocker(hubCredentialLock{
			userDID: user.HubUserDid,
		}),
		func(q sqlc.Querier) (sqlc.CreateHubLoginChallengeRow, error) {
			return q.CreateHubLoginChallenge(
				r.Context(), sqlc.CreateHubLoginChallengeParams{
					HubUserDid:           user.HubUserDid,
					VerifiedPasswordHash: user.PasswordHash,
					TokenHash:            tokenHash,
					Remembered:           remembered,
					ExpiresAt:            dbvalue.Timestamp(expiresAt),
					TenantID:             s.TenantID,
				},
			)
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			s.AuthenticationProblem(
				r.Context(), w, problem.InvalidCredentialsError,
				hubauthn.LoginChallenge,
			)
			return
		}
		s.InternalError(r.Context(), w, "create Hub login challenge", err)
		return
	}
	if challenge.ExpiresAt.Valid {
		expiresAt = challenge.ExpiresAt.Time
	}
	s.JSON(r.Context(), w, http.StatusOK, auth.LoginTOTPRequiredResponse{
		AuthenticationState:     auth.AuthenticationStateTOTPRequired,
		LoginChallengeToken:     auth.HubLoginChallengeToken(token),
		LoginChallengeExpiresAt: expiresAt.UTC(),
	})
}

func Reauthenticate(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request auth.ReauthenticateRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		identity, _ := middleware.HubIdentityFromContext(r.Context())
		passwordHash, err := s.Queries.GetHubPasswordForReauthentication(
			r.Context(), sqlc.GetHubPasswordForReauthenticationParams{
				HubSessionID: identity.SessionID,
				HubUserDid:   identity.UserDID,
			},
		)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				s.Problem(r.Context(), w, problem.IncorrectPasswordError)
				return
			}
			s.InternalError(r.Context(), w, "get Hub password", err)
			return
		}
		if err := credentials.ComparePassword(
			passwordHash, string(request.Password),
		); err != nil {
			if !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
				s.InternalError(r.Context(), w, "compare Hub password", err)
				return
			}
			s.Problem(r.Context(), w, problem.IncorrectPasswordError)
			return
		}
		authenticatedAt, err := handlerauth.Statement(r.Context(), s, identity.CountryShardID,
			func(q sqlc.Querier) (pgtype.Timestamptz, error) {
				return q.ReauthenticateHubSession(r.Context(), sqlc.ReauthenticateHubSessionParams{
					HubSessionID:         identity.SessionID,
					HubUserDid:           identity.UserDID,
					VerifiedPasswordHash: passwordHash,
					TenantID:             s.TenantID,
				})
			})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				s.Problem(r.Context(), w, problem.IncorrectPasswordError)
				return
			}
			s.InternalError(r.Context(), w, "reauthenticate Hub session", err)
			return
		}
		s.JSON(r.Context(), w, http.StatusOK, auth.ReauthenticateResponse{
			SessionAuthenticatedAt: authenticatedAt.Time.UTC(),
		})
	}
}

func authenticatedSessionResponse(
	token string, expiresAt time.Time, handle string,
	preferredLanguage, residentCountry string,
) auth.AuthenticatedSessionResponse {
	return auth.AuthenticatedSessionResponse{
		SessionToken:      auth.HubSessionToken(token),
		SessionExpiresAt:  expiresAt.UTC(),
		PreferredLanguage: hub.FrontendLocale(preferredLanguage),
		ResidentCountry:   common.CountryCode(residentCountry),
		Handle:            hub.HubHandle(handle),
	}
}
