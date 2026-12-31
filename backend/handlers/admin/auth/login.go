package auth

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	adminspec "github.com/vetchium/src/typespec/admin"
	adminauth "github.com/vetchium/src/typespec/admin/auth"
	adminproblem "github.com/vetchium/src/typespec/problem/admin"

	"golang.org/x/crypto/bcrypt"

	adminruntime "backend/internal/admin"
	adminauthn "backend/internal/admin/auth"
	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	"backend/internal/middleware"
)

const loginChallengeTTL = 5 * time.Minute

func Reauthenticate(s *adminruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var request adminauth.ReauthenticateRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		identity, _ := middleware.AdminIdentityFromContext(ctx)
		passwordHash, err := s.Queries.GetAdminPasswordForReauthentication(
			ctx, sqlc.GetAdminPasswordForReauthenticationParams{
				AdminSessionID: identity.SessionID,
				AdminUserID:    identity.UserID,
			},
		)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				s.Problem(ctx, w, adminproblem.IncorrectPasswordError)
				return
			}
			s.InternalError(ctx, w, "get admin password for reauthentication", err)
			return
		}
		if err := credentials.ComparePassword(
			passwordHash, string(request.Password),
		); err != nil {
			if !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
				s.InternalError(ctx, w, "compare admin password", err)
				return
			}
			s.Problem(ctx, w, adminproblem.IncorrectPasswordError)
			return
		}
		authenticatedAt, err := handlerauth.Statement(ctx, s, 0,
			func(q sqlc.Querier) (pgtype.Timestamptz, error) {
				return q.ReauthenticateAdminSession(ctx, sqlc.ReauthenticateAdminSessionParams{
					AdminSessionID:       identity.SessionID,
					AdminUserID:          identity.UserID,
					VerifiedPasswordHash: passwordHash,
					TenantID:             s.TenantID,
				})
			})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				s.Problem(ctx, w, adminproblem.IncorrectPasswordError)
				return
			}
			s.InternalError(ctx, w, "reauthenticate admin session", err)
			return
		}
		s.JSON(ctx, w, http.StatusOK, adminauth.ReauthenticateResponse{
			SessionAuthenticatedAt: authenticatedAt.Time.UTC(),
		})
	}
}

func Login(s *adminruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var request adminauth.LoginRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		adminUser, err := s.Queries.GetAdminUserForLogin(
			ctx, string(request.EmailAddress),
		)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				credentials.CompareUnknownPassword(string(request.Password))
				s.AuthenticationProblem(
					ctx, w, adminproblem.InvalidCredentialsError,
					adminauthn.LoginChallenge,
				)
				return
			}
			s.InternalError(ctx, w, "get admin user for login", err)
			return
		}
		if err := credentials.ComparePassword(
			adminUser.PasswordHash, string(request.Password),
		); err != nil {
			if !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
				s.InternalError(ctx, w, "compare admin password", err)
				return
			}
			s.AuthenticationProblem(
				ctx, w, adminproblem.InvalidCredentialsError,
				adminauthn.LoginChallenge,
			)
			return
		}
		if adminUser.AdminUserState != sqlc.VetchiumAdminUserStateActive {
			s.Problem(ctx, w, adminproblem.AdminUserDisabledError)
			return
		}

		w.Header().Set("Cache-Control", "no-store")
		if adminUser.TotpEnabled {
			loginWithTOTP(s, w, r, adminUser)
			return
		}
		loginWithoutTOTP(s, w, r, adminUser)
	}
}

func loginWithoutTOTP(
	s *adminruntime.Server, w http.ResponseWriter, r *http.Request,
	adminUser sqlc.GetAdminUserForLoginRow,
) {
	token, tokenHash, err := credentials.NewToken()
	if err != nil {
		s.InternalError(r.Context(), w, "generate admin session token", err)
		return
	}
	expiresAt := s.CurrentTime().Add(s.SessionDuration(false))
	session, err := handlerauth.Statement(r.Context(), s, 0,
		func(q sqlc.Querier) (sqlc.CreateAdminSessionRow, error) {
			return q.CreateAdminSession(r.Context(), sqlc.CreateAdminSessionParams{
				SessionTokenHash:     tokenHash,
				AdminUserID:          adminUser.AdminUserID,
				ExpiresAt:            dbvalue.Timestamp(expiresAt),
				VerifiedPasswordHash: adminUser.PasswordHash,
				TenantID:             s.TenantID,
			})
		})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			s.AuthenticationProblem(
				r.Context(), w, adminproblem.InvalidCredentialsError,
				adminauthn.LoginChallenge,
			)
			return
		}
		s.InternalError(r.Context(), w, "create admin session", err)
		return
	}
	if session.ExpiresAt.Valid {
		expiresAt = session.ExpiresAt.Time
	}
	s.JSON(r.Context(), w, http.StatusOK, adminauth.LoginAuthenticatedResponse{
		AuthenticationState: adminauth.AuthenticationStateAuthenticated,
		AuthenticatedSessionResponse: adminauth.AuthenticatedSessionResponse{
			SessionToken:      adminauth.AdminSessionToken(token),
			SessionExpiresAt:  expiresAt.UTC(),
			PreferredLanguage: adminspec.FrontendLocale(adminUser.PreferredLanguage),
		},
	})
}

func loginWithTOTP(
	s *adminruntime.Server, w http.ResponseWriter, r *http.Request,
	adminUser sqlc.GetAdminUserForLoginRow,
) {
	token, tokenHash, err := credentials.NewToken()
	if err != nil {
		s.InternalError(r.Context(), w, "generate login challenge token", err)
		return
	}
	expiresAt := s.CurrentTime().Add(loginChallengeTTL)
	challenge, err := handlerauth.WithCredentialLock(
		s, r, 0, adminCredentialLocker(adminCredentialLock{
			userID: adminUser.AdminUserID,
		}),
		func(q sqlc.Querier) (sqlc.CreateAdminLoginChallengeRow, error) {
			return q.CreateAdminLoginChallenge(
				r.Context(), sqlc.CreateAdminLoginChallengeParams{
					AdminUserID:          adminUser.AdminUserID,
					TokenHash:            tokenHash,
					VerifiedPasswordHash: adminUser.PasswordHash,
					ExpiresAt: pgtype.Timestamptz{
						Time: expiresAt, Valid: true,
					},
					TenantID: s.TenantID,
				},
			)
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			s.AuthenticationProblem(
				r.Context(), w, adminproblem.InvalidCredentialsError,
				adminauthn.LoginChallenge,
			)
			return
		}
		s.InternalError(r.Context(), w, "create login challenge", err)
		return
	}
	if challenge.ExpiresAt.Valid {
		expiresAt = challenge.ExpiresAt.Time
	}
	s.JSON(r.Context(), w, http.StatusOK, adminauth.LoginTOTPRequiredResponse{
		AuthenticationState:     adminauth.AuthenticationStateTOTPRequired,
		LoginChallengeToken:     adminauth.AdminLoginChallengeToken(token),
		LoginChallengeExpiresAt: expiresAt.UTC(),
	})
}
