package auth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	hubauth "github.com/vetchium/src/typespec/hub/auth"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	hubauthn "backend/internal/hub/auth"
	"backend/internal/hub/signupcompletion"
	"backend/internal/shardtx"
)

const signupTTL = 24 * time.Hour

type signupEmailPayload struct {
	DisplayName     string    `json:"display_name"`
	VerificationURL string    `json:"verification_url"`
	ExpiresAt       time.Time `json:"expires_at"`
}

// signupAlreadyRegisteredEmailPayload deliberately carries no signup link.
type signupAlreadyRegisteredEmailPayload struct {
	DisplayName string             `json:"display_name"`
	DataCountry common.CountryCode `json:"data_country"`
	Location    string             `json:"location"`
	SignInURL   string             `json:"sign_in_url"`
}

//vetchium:multiple-commits ends a request of another country_shard before it creates the new one
func RequestSignup(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubauth.RequestSignupRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		emailAddress := string(request.EmailAddress)
		domain := emailAddress[strings.LastIndexByte(emailAddress, '@')+1:]
		now := s.CurrentTime()

		// The number of a country that the tenant does not hold is 0: the
		// request is refused inside the operation, so a replay keeps its answer.
		admitted := s.Countries.AllowsHubSignup(s.TenantID, request.DataCountry)
		var shardID int32
		if admitted {
			id, err := s.Directory.CountryShardID(r.Context(),
				request.DataCountry, directoryspec.TenantID(s.TenantID))
			if err != nil {
				s.InternalError(r.Context(), w, "find signup country_shard", err)
				return
			}
			shardID = int32(id)
		}

		// The refusals below must not depend on the address, so a request
		// that is bound for one of them looks up no account.
		open := s.Signup.Enabled && s.Countries.HubSignupEnabled(s.TenantID)
		var account registeredAccount
		if open && admitted {
			found, err := findRegisteredAccount(s, r, emailAddress)
			if err != nil {
				s.InternalError(r.Context(), w, "find registered Hub account", err)
				return
			}
			account = found
		}
		var registeredCiphertext []byte
		var registeredElsewhereShard pgtype.Int4
		if account.shardID != 0 {
			var err error
			registeredCiphertext, err = encryptRegisteredPayload(
				s, r, string(request.DisplayName), account.shardID, shardID,
			)
			switch {
			// A failure here takes the normal path (GU-SIG-002): an error
			// answer would tell the caller that the address has an account.
			case err != nil:
				s.WarnContext(
					r.Context(), "cannot name the tenant of a Hub account",
					"event", "hub_account_home_tenant_unknown", "error", err,
				)
			case account.elsewhere:
				registeredElsewhereShard = pgtype.Int4{
					Int32: int32(account.shardID), Valid: true,
				}
			}
		}

		location := s.Countries.Location(s.TenantID)
		restarted := false

		handlerauth.RunIdempotent(
			s, w, r, shardID, "hub:request-signup", emailAddress, key, request,
			now.Add(signupTTL),
			func(q *sqlc.Queries) (
				handlerauth.Result[struct{}], *handlerauth.Problem, error,
			) {
				if !open {
					return handlerauth.Failure[struct{}](hubproblem.SignupUnavailableError)
				}
				if !admitted {
					return handlerauth.Failure[struct{}](problem.SignupCountryNotAvailableError)
				}
				token, tokenHash, err := credentials.NewToken()
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				requestID, err := dbvalue.NewUUID()
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				expiresAt := now.Add(signupTTL)
				payload, err := json.Marshal(signupEmailPayload{
					DisplayName: string(request.DisplayName),
					VerificationURL: handlerauth.EmailLink(
						s.PublicBaseURL, "/complete-signup",
						request.DataCountry, location, token,
					),
					ExpiresAt: expiresAt,
				})
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				outboxKey, err := s.Keys.Subkey(r.Context(), shardID, "outbox")
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				ciphertext, err := credentials.Encrypt(outboxKey, payload)
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				result, err := q.CreateHubSignupRequest(
					r.Context(), sqlc.CreateHubSignupRequestParams{
						EmailDomain:                 domain,
						EmailAddress:                emailAddress,
						HubSignupRequestID:          requestID,
						DisplayName:                 string(request.DisplayName),
						PreferredLanguage:           string(request.PreferredLanguage),
						DataCountry:                 string(request.DataCountry),
						TokenHash:                   tokenHash,
						ExpiresAt:                   dbvalue.Timestamp(expiresAt),
						RegisteredElsewhereShardID:  registeredElsewhereShard,
						PayloadCiphertext:           ciphertext,
						RegisteredPayloadCiphertext: registeredCiphertext,
						TenantID:                    s.TenantID,
						IdempotencyKey:              dbvalue.Text(string(key)),
					},
				)
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				if result == "not_stored" && !restarted {
					restart, err := supersedeOtherCountry(
						s, r, q, emailAddress, shardID, string(key),
					)
					if err != nil {
						return handlerauth.Result[struct{}]{}, nil, err
					}
					if restart != nil {
						restarted = true
						return handlerauth.Result[struct{}]{}, nil, restart
					}
				}
				if result == "domain_not_allowed" {
					return handlerauth.Result[struct{}]{}, &handlerauth.Problem{
						Details: hubproblem.SignupDomainNotAllowedError,
					}, nil
				}
				return handlerauth.Result[struct{}]{
					Status: http.StatusAccepted, Body: struct{}{},
				}, nil, nil
			},
		)
	}
}

// supersedeOtherCountry answers a restart when the request that blocked the
// new one is of another data country: it ends in a transaction with its own
// number (CS-SGN-003). It answers nil when a completion holds the request.
func supersedeOtherCountry(
	s *hubruntime.Server, r *http.Request, q *sqlc.Queries,
	emailAddress string, shardID int32, key string,
) (*handlerauth.Restart, error) {
	other, err := q.FindHubSignupRequestShard(r.Context(), emailAddress)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && other == shardID) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &handlerauth.Restart{Between: func(ctx context.Context) error {
		return shardtx.Run(ctx, s.DB, other, func(tx pgx.Tx) error {
			return sqlc.New(tx).SupersedeHubSignupRequest(ctx,
				sqlc.SupersedeHubSignupRequestParams{
					EmailAddress: emailAddress, CountryShardID: other,
					TenantID: s.TenantID, IdempotencyKey: dbvalue.Text(key),
				})
		})
	}}, nil
}

type registeredAccount struct {
	shardID   directoryspec.CountryShardID
	elsewhere bool
}

// findRegisteredAccount finds the account of an address, here or in another
// tenant (GU-SIG-002). It runs outside the idempotent transaction: the lookup
// in the directory is a network call, and an errored or not-found result must
// not block signup. The response is the identical 202 either way, and the call
// is made for every address, so neither the answer nor its timing tells whether
// an address has an account here.
func findRegisteredAccount(
	s *hubruntime.Server, r *http.Request, emailAddress string,
) (registeredAccount, error) {
	number, localErr := s.Queries.GetHubRegisteredAccountShard(
		r.Context(), emailAddress,
	)
	if localErr != nil && !errors.Is(localErr, pgx.ErrNoRows) {
		return registeredAccount{}, localErr
	}
	resolved, details, err := s.Directory.ResolveHubAccountEmail(
		r.Context(), directoryspec.ResolveHubAccountEmailRequest{
			EmailDigest: directoryspec.EmailDigest(
				hex.EncodeToString(s.DigestKey.HubAccountEmail(emailAddress)),
			),
			DigestKeyID: directoryspec.DigestKeyID(s.DigestKey.ID()),
		},
	)
	// An account here wins over the directory's answer.
	if localErr == nil {
		return registeredAccount{
			shardID: directoryspec.CountryShardID(number),
		}, nil
	}
	if err != nil || details != nil ||
		string(resolved.HomeTenantID) == s.TenantID {
		return registeredAccount{}, nil
	}
	return registeredAccount{
		shardID: resolved.CountryShardID, elsewhere: true,
	}, nil
}

func encryptRegisteredPayload(
	s *hubruntime.Server, r *http.Request, displayName string,
	accountShardID directoryspec.CountryShardID, rowShardID int32,
) ([]byte, error) {
	shard, err := s.Directory.CountryShard(r.Context(), accountShardID)
	if err != nil {
		return nil, err
	}
	location := s.Countries.Location(string(shard.TenantID))
	if location == "" {
		return nil, fmt.Errorf("the country table has no tenant %s", shard.TenantID)
	}
	payload, err := json.Marshal(signupAlreadyRegisteredEmailPayload{
		DisplayName: displayName,
		DataCountry: shard.DataCountry, Location: location,
		SignInURL: handlerauth.EmailLink(
			s.PublicBaseURL, "/login", shard.DataCountry, location, "",
		),
	})
	if err != nil {
		return nil, err
	}
	// The notice is a row of the request's number, not of the account's.
	key, err := s.Keys.Subkey(r.Context(), rowShardID, "outbox")
	if err != nil {
		return nil, err
	}
	return credentials.Encrypt(key, payload)
}

func GetSignupDetails(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubauth.GetSignupDetailsRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		emailAddress, err := s.Queries.GetHubSignupDetails(
			r.Context(), credentials.TokenHash(string(request.SignupToken)),
		)
		if errors.Is(err, pgx.ErrNoRows) {
			s.AuthenticationProblem(
				r.Context(), w, hubproblem.InvalidSignupTokenError,
				hubauthn.SignupChallenge,
			)
			return
		}
		if err != nil {
			s.InternalError(r.Context(), w, "get Hub signup details", err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, hubauth.SignupDetailsResponse{
			EmailAddress: common.EmailAddress(emailAddress),
		})
	}
}

func CompleteSignup(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request hubauth.CompleteSignupRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		if !s.Signup.Enabled {
			s.Problem(r.Context(), w, hubproblem.SignupUnavailableError)
			return
		}
		result, err := s.SignupCompletion.Start(
			r.Context(), request, key,
			func(country common.CountryCode) bool {
				return s.Countries.AllowsHubSignup(s.TenantID, country)
			},
		)
		var elsewhere *signupcompletion.ErrRegisteredElsewhere
		switch {
		case errors.Is(err, signupcompletion.ErrInvalidToken),
			errors.Is(err, signupcompletion.ErrExpired):
			s.AuthenticationProblem(
				r.Context(), w, hubproblem.InvalidSignupTokenError,
				hubauthn.SignupChallenge,
			)
		case errors.As(err, &elsewhere):
			// The account is unknown only when the coordinator lookup at
			// completion time itself failed, and its tenant may be missing
			// from the country table; either way there is no location to
			// offer (GU-SIG-005).
			var shard directoryspec.CountryShard
			var location string
			if elsewhere.CountryShardID != 0 {
				found, err := s.Directory.CountryShard(
					r.Context(), elsewhere.CountryShardID,
				)
				if err != nil {
					s.WarnContext(
						r.Context(), "find the homed-elsewhere country_shard",
						"event", "hub_account_home_tenant_unknown", "error", err,
					)
				} else {
					shard = found
					location = s.Countries.Location(string(found.TenantID))
				}
			}
			if location == "" {
				s.AuthenticationProblem(
					r.Context(), w, hubproblem.InvalidSignupTokenError,
					hubauthn.SignupChallenge,
				)
				return
			}
			s.Problem(r.Context(), w, hubproblem.HubAccountHomedElsewhereError(
				shard.DataCountry, location,
			))
		case errors.Is(err, signupcompletion.ErrIdempotencyConflict):
			s.Problem(r.Context(), w, problem.IdempotencyKeyConflictError)
		case errors.Is(err, signupcompletion.ErrPending):
			w.Header().Set("Cache-Control", "no-store")
			s.JSON(r.Context(), w, http.StatusAccepted,
				hubauth.SignupCompletionPendingResponse{
					OperationID: result.OperationID,
				},
			)
		case err != nil:
			s.InternalError(r.Context(), w, "complete Hub signup", err)
		default:
			w.Header().Set("Cache-Control", "no-store")
			s.JSON(r.Context(), w, http.StatusCreated, result.Response)
		}
	}
}
