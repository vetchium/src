package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/orgs"
	orgsauth "github.com/vetchium/src/typespec/orgs/auth"
	"github.com/vetchium/src/typespec/problem"
	orgsproblem "github.com/vetchium/src/typespec/problem/orgs"

	"backend/internal/apiserver"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/dnsverify"
	"backend/internal/handlerauth"
	orgsruntime "backend/internal/orgs"
	orgsauthn "backend/internal/orgs/auth"
	"backend/internal/orgs/orgmail"
	"backend/internal/orgs/signupcompletion"
	"backend/internal/shardtx"
)

const requestSignupOperation = "orgs:request-signup"

//vetchium:multiple-commits ends a request of another country_shard before it creates the new one
func RequestSignup(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request orgsauth.RequestSignupRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		if !s.Signup.Enabled {
			s.Problem(r.Context(), w, orgsproblem.SignupUnavailableError)
			return
		}
		if !s.AllowSpecialUseDomains &&
			orgs.IsSpecialUseDomain(request.Domain()) {
			s.Problem(r.Context(), w, orgsproblem.SignupDomainBlockedError)
			return
		}
		emailAddress := string(request.EmailAddress)
		domain := string(request.Domain())

		// The global lookup is a network call, so it runs before the
		// idempotent transaction. A key that already holds a response skips
		// it: a replay keeps its original result even if the domain was
		// claimed since.
		ownedElsewhere := false
		_, err := s.Queries.GetIdempotency(
			r.Context(), sqlc.GetIdempotencyParams{
				Operation: requestSignupOperation, BindingID: emailAddress,
				IdempotencyKey: string(key),
			},
		)
		if errors.Is(err, pgx.ErrNoRows) {
			owned, available := resolveDomainOwner(s, r, domain)
			if !available {
				s.Problem(r.Context(), w, orgsproblem.DirectoryUnavailableError)
				return
			}
			ownedElsewhere = owned
		} else if err != nil {
			s.InternalError(r.Context(), w, "get Org signup idempotency", err)
			return
		}

		// The number of a country that the tenant does not hold is 0: the
		// request is refused inside the operation, so a replay keeps its answer.
		admitted := s.Countries.Holds(s.TenantID, request.DataCountry)
		var shardID int32
		if admitted {
			id, err := s.Directory.CountryShardID(r.Context(),
				request.DataCountry, directoryspec.TenantID(s.TenantID))
			if err != nil {
				s.WarnContext(
					r.Context(), "global directory unavailable",
					"event", "org_directory_unavailable", "error", err,
				)
				s.Problem(r.Context(), w, orgsproblem.DirectoryUnavailableError)
				return
			}
			shardID = int32(id)
		}

		now := s.CurrentTime()
		restarted := false
		handlerauth.RunIdempotent(
			s, w, r, shardID, requestSignupOperation, emailAddress, key, request,
			now.Add(24*time.Hour),
			func(q *sqlc.Queries) (
				handlerauth.Result[struct{}], *handlerauth.Problem, error,
			) {
				if !admitted {
					return handlerauth.Failure[struct{}](
						problem.SignupCountryNotAvailableError,
					)
				}
				if ownedElsewhere {
					return handlerauth.Failure[struct{}](
						orgsproblem.DomainAlreadyOwnedError,
					)
				}
				result, stored, err := createSignupRequest(
					s, r, q, request, shardID, string(key), now,
				)
				if err != nil {
					return handlerauth.Result[struct{}]{}, nil, err
				}
				if !stored && !restarted {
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
				return result.answer()
			},
		)
	}
}

func createSignupRequest(
	s *orgsruntime.Server, r *http.Request, q *sqlc.Queries,
	request orgsauth.RequestSignupRequest, shardID int32, key string,
	now time.Time,
) (signupOutcome, bool, error) {
	emailAddress := string(request.EmailAddress)
	domain := string(request.Domain())
	linkToken, linkHash, err := credentials.NewToken()
	if err != nil {
		return "", false, err
	}
	dnsToken, err := dnsverify.NewToken()
	if err != nil {
		return "", false, err
	}
	requestID, err := dbvalue.NewUUID()
	if err != nil {
		return "", false, err
	}
	expiresAt := now.Add(s.SignupTTL)
	outboxKey, err := s.Keys.Subkey(r.Context(), shardID, "outbox")
	if err != nil {
		return "", false, err
	}
	dnsPayload, err := orgmail.Encrypt(outboxKey, orgmail.Payload{
		Domain:      domain,
		RecordName:  dnsverify.RecordName(domain),
		RecordValue: dnsverify.RecordValue(dnsToken),
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		return "", false, err
	}
	linkPayload, err := orgmail.Encrypt(outboxKey, orgmail.Payload{
		Domain: domain,
		ActionURL: handlerauth.EmailLink(
			s.PublicBaseURL, "/complete-signup",
			request.DataCountry, s.Countries.Location(s.TenantID), linkToken,
		),
		ExpiresAt: expiresAt,
	})
	if err != nil {
		return "", false, err
	}
	result, err := q.CreateOrgSignupRequest(
		r.Context(), sqlc.CreateOrgSignupRequestParams{
			OrgSignupRequestID:    requestID,
			EmailAddress:          emailAddress,
			Domain:                domain,
			PreferredLanguage:     string(request.PreferredLanguage),
			DataCountry:           string(request.DataCountry),
			VerificationToken:     dnsToken,
			TokenHash:             linkHash,
			ExpiresAt:             dbvalue.Timestamp(expiresAt),
			DnsPayloadCiphertext:  dnsPayload,
			LinkPayloadCiphertext: linkPayload,
			TenantID:              s.TenantID,
			IdempotencyKey:        dbvalue.Text(key),
		},
	)
	if err != nil {
		return "", false, err
	}
	return signupOutcome(result), result != "not_stored", nil
}

// signupOutcome is what the create query did with a request.
type signupOutcome string

// answer is the response. A request that stored nothing, and that no other
// request blocks, is answered like any accepted one.
func (o signupOutcome) answer() (
	handlerauth.Result[struct{}], *handlerauth.Problem, error,
) {
	switch o {
	case "blocked":
		return handlerauth.Failure[struct{}](
			orgsproblem.SignupDomainBlockedError,
		)
	case "owned":
		return handlerauth.Failure[struct{}](
			orgsproblem.DomainAlreadyOwnedError,
		)
	}
	return handlerauth.Result[struct{}]{
		Status: http.StatusAccepted, Body: struct{}{},
	}, nil, nil
}

// supersedeOtherCountry answers a restart when the request that blocked the
// new one is of another data country: it ends in a transaction with its own
// number (CS-SGN-003).
func supersedeOtherCountry(
	s *orgsruntime.Server, r *http.Request, q *sqlc.Queries,
	emailAddress string, shardID int32, key string,
) (*handlerauth.Restart, error) {
	other, err := q.FindOrgSignupRequestShard(r.Context(), emailAddress)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && other == shardID) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &handlerauth.Restart{Between: func(ctx context.Context) error {
		return shardtx.Run(ctx, s.DB, other, func(tx pgx.Tx) error {
			return sqlc.New(tx).SupersedeOrgSignupRequest(ctx,
				sqlc.SupersedeOrgSignupRequestParams{
					EmailAddress: emailAddress, CountryShardID: other,
					TenantID: s.TenantID, IdempotencyKey: dbvalue.Text(key),
				})
		})
	}}, nil
}

// resolveDomainOwner reports whether an active Org in any tenant owns the
// domain. available is false when the directory cannot answer, and the caller
// fails closed.
func resolveDomainOwner(
	s *orgsruntime.Server, r *http.Request, domain string,
) (owned, available bool) {
	_, details, err := s.Directory.ResolveOrgDomain(
		r.Context(), directoryspec.ResolveOrgDomainRequest{
			Domain: orgsDomain(domain),
		},
	)
	switch {
	case err != nil:
		s.WarnContext(
			r.Context(), "global directory unavailable",
			"event", "org_directory_unavailable", "error", err,
		)
		return false, false
	case details == nil:
		return true, true
	case details.Status == http.StatusNotFound:
		return false, true
	default:
		s.WarnContext(
			r.Context(), "global directory refused Org domain lookup",
			"event", "org_directory_unavailable",
			"problemType", details.Type,
		)
		return false, false
	}
}

func GetSignupDetails(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request orgsauth.GetSignupDetailsRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		details, err := s.Queries.GetOrgSignupDetails(
			r.Context(), credentials.TokenHash(string(request.SignupToken)),
		)
		if errors.Is(err, pgx.ErrNoRows) {
			s.AuthenticationProblem(
				r.Context(), w, orgsproblem.InvalidSignupTokenError,
				orgsauthn.SignupChallenge,
			)
			return
		}
		if err != nil {
			s.InternalError(r.Context(), w, "get Org signup details", err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusOK, orgsauth.SignupDetailsResponse{
			Domain:         orgsDomain(details.Domain),
			DNSRecordName:  dnsverify.RecordName(details.Domain),
			DNSRecordValue: dnsverify.RecordValue(details.VerificationToken),
			ExpiresAt:      details.ExpiresAt.Time.UTC(),
		})
	}
}

func CompleteSignup(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request orgsauth.CompleteSignupRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		if !s.Signup.Enabled {
			s.Problem(r.Context(), w, orgsproblem.SignupUnavailableError)
			return
		}
		result, err := s.SignupCompletion.Start(r.Context(), request, key)
		switch {
		case errors.Is(err, signupcompletion.ErrInvalidToken),
			errors.Is(err, signupcompletion.ErrExpired):
			s.AuthenticationProblem(
				r.Context(), w, orgsproblem.InvalidSignupTokenError,
				orgsauthn.SignupChallenge,
			)
		case errors.Is(err, signupcompletion.ErrIdempotencyConflict):
			s.Problem(r.Context(), w, problem.IdempotencyKeyConflictError)
		case errors.Is(err, signupcompletion.ErrDomainBlocked):
			s.Problem(r.Context(), w, orgsproblem.SignupDomainBlockedError)
		case errors.Is(err, signupcompletion.ErrDomainOwned):
			s.Problem(r.Context(), w, orgsproblem.DomainAlreadyOwnedError)
		case errors.Is(err, signupcompletion.ErrRecordNotFound):
			s.Problem(r.Context(), w, orgsproblem.DNSRecordNotFoundError)
		case errors.Is(err, signupcompletion.ErrDirectoryUnavailable):
			s.WarnContext(
				r.Context(), "global directory unavailable",
				"event", "org_directory_unavailable", "error", err,
			)
			s.Problem(r.Context(), w, orgsproblem.DirectoryUnavailableError)
		case errors.Is(err, signupcompletion.ErrPending):
			w.Header().Set("Cache-Control", "no-store")
			s.JSON(r.Context(), w, http.StatusAccepted,
				orgsauth.SignupCompletionPendingResponse{
					OperationID: result.OperationID,
				},
			)
		case err != nil:
			s.InternalError(r.Context(), w, "complete Org signup", err)
		default:
			w.Header().Set("Cache-Control", "no-store")
			s.JSON(r.Context(), w, http.StatusCreated, result.Response)
		}
	}
}
