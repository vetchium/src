package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	hubauth "github.com/vetchium/src/typespec/hub/auth"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/middleware"
)

const passwordResetTTL = 30 * time.Minute

type passwordResetEmailPayload struct {
	ResetURL  string    `json:"reset_url"`
	ExpiresAt time.Time `json:"expires_at"`
}

func RequestPasswordReset(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubauth.RequestPasswordResetRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		emailAddress := string(request.EmailAddress)
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		now := s.CurrentTime()
		number, err := handlerauth.ShardOrZero(
			s.Queries.GetHubPasswordResetAccountShard(r.Context(), emailAddress),
		)
		if err != nil {
			s.InternalError(r.Context(), w, "find Hub account for password reset", err)
			return
		}
		// Number 0 matches no account, and queues no email.
		var country common.CountryCode
		if number != 0 {
			shard, err := s.Directory.CountryShard(
				r.Context(), directoryspec.CountryShardID(number),
			)
			if err != nil {
				s.InternalError(r.Context(), w, "find Hub account country", err)
				return
			}
			country = shard.DataCountry
		}
		handlerauth.RunIdempotent(
			s, w, r, number, "hub:request-password-reset", emailAddress, key,
			request, now.Add(24*time.Hour),
			func(q *sqlc.Queries) (
				handlerauth.Result[struct{}], *handlerauth.Problem, error,
			) {
				token, tokenHash, err := credentials.NewToken()
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				expiresAt := now.Add(passwordResetTTL)
				payload, err := json.Marshal(passwordResetEmailPayload{
					ResetURL: handlerauth.EmailLink(
						s.PublicBaseURL, "/reset-password", country,
						s.Countries.Location(s.TenantID), token,
					),
					ExpiresAt: expiresAt,
				})
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				outboxKey, err := s.Keys.Subkey(r.Context(), number, "outbox")
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				ciphertext, err := credentials.Encrypt(outboxKey, payload)
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				_, err = q.CreateHubPasswordReset(
					r.Context(), sqlc.CreateHubPasswordResetParams{
						EmailAddress: emailAddress, TokenHash: tokenHash,
						ExpiresAt:         dbvalue.Timestamp(expiresAt),
						PayloadCiphertext: ciphertext, TenantID: s.TenantID,
						IdempotencyKey: dbvalue.Text(string(key)),
					},
				)
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				return handlerauth.Result[struct{}]{
					Status: http.StatusAccepted, Body: struct{}{},
				}, nil, nil
			},
		)
	}
}

func CompletePasswordReset(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubauth.CompletePasswordResetRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		resetHash := credentials.TokenHash(string(request.ResetToken))
		binding := base64.RawURLEncoding.EncodeToString(resetHash)
		number, err := handlerauth.ShardOrZero(
			s.Queries.GetHubPasswordResetTokenShard(r.Context(), resetHash),
		)
		if err != nil {
			s.InternalError(r.Context(), w, "find Hub password reset", err)
			return
		}
		handlerauth.RunIdempotent(
			s, w, r, number, "hub:complete-password-reset", binding, key,
			request, s.CurrentTime().Add(24*time.Hour),
			func(q *sqlc.Queries) (
				handlerauth.Result[struct{}], *handlerauth.Problem, error,
			) {
				return handlerauth.PasswordReset{
					ResetTokenHash: resetHash,
					NewPassword:    string(request.NewPassword),
					IdempotencyKey: key,
					TenantID:       s.TenantID,
					InvalidToken:   hubproblem.InvalidPasswordResetTokenError,
					Challenge:      hubauthn.PasswordResetChallenge,
					ResolveUser:    resolveHubPasswordResetUser,
					LockUser:       lockHubUser,
					Complete:       completeHubPasswordReset,
				}.Run(r.Context(), q)
			},
		)
	}
}

func resolveHubPasswordResetUser(
	ctx context.Context, q *sqlc.Queries, tokenHash []byte,
) (pgtype.UUID, error) {
	return q.ResolveHubPasswordResetUser(ctx, tokenHash)
}

func lockHubUser(
	ctx context.Context, q *sqlc.Queries, userDID pgtype.UUID,
) error {
	_, err := q.LockHubUserCredentialMutation(ctx, userDID)
	return err
}

func completeHubPasswordReset(
	ctx context.Context, q *sqlc.Queries,
	reset handlerauth.CompletedPasswordReset,
) (bool, error) {
	return q.CompleteHubPasswordReset(
		ctx, sqlc.CompleteHubPasswordResetParams{
			ResetTokenHash: reset.ResetTokenHash,
			PasswordHash:   reset.PasswordHash,
			TenantID:       reset.TenantID,
			IdempotencyKey: reset.IdempotencyKey,
		},
	)
}

func ChangePassword(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubauth.ChangePasswordRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		identity, _ := middleware.HubIdentityFromContext(r.Context())
		handlerauth.ChangePassword(
			s, w, r, "change Hub password",
			string(request.NewPassword),
			// The lock is a statement of its own, so the change sees and
			// deletes a session that a sign-in committed while it waited.
			func(ctx context.Context, hash string) (bool, error) {
				return handlerauth.WithCredentialLock(
					s, r, identity.CountryShardID, hubCredentialLocker(hubCredentialLock{
						userDID: identity.UserDID,
					}),
					func(q sqlc.Querier) (bool, error) {
						return q.ChangeHubPassword(
							ctx, sqlc.ChangeHubPasswordParams{
								PasswordHash:        hash,
								HubUserDid:          identity.UserDID,
								CurrentHubSessionID: identity.SessionID,
								TenantID:            s.TenantID,
							},
						)
					},
				)
			},
			hubproblem.AuthenticationRequiredError,
			hubauthn.BearerChallenge,
		)
	}
}
