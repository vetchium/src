package handlerauth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/idempotency"
)

type IdempotencyServer interface {
	apiserver.RuntimeServer
	EncryptIdempotency([]byte) ([]byte, error)
	DecryptIdempotency([]byte) ([]byte, error)
}

type Problem = idempotency.APIProblem
type Result[T any] = idempotency.Result[T]

func IdempotencyKey(
	s IdempotencyServer, w http.ResponseWriter, r *http.Request,
) (common.IdempotencyKey, bool) {
	return idempotency.Key(s.HandlerRuntime(), w, r)
}

// Failure returns an expected problem that carries no authentication
// challenge. A 401 belongs in AuthenticationFailure instead.
func Failure[T any](details problem.Body) (Result[T], *Problem, error) {
	return Result[T]{}, &Problem{Details: details}, nil
}

// AuthenticationFailure returns a 401 together with the WWW-Authenticate
// challenge RFC 9110 requires. The replay path reproduces both.
func AuthenticationFailure[T any](
	details problem.Body, challenge string,
) (Result[T], *Problem, error) {
	return Result[T]{}, &Problem{
		Details: details, WWWAuthenticate: challenge,
	}, nil
}

// CommittedFailure persists a client-visible rejection together with a
// deliberate state change, such as incrementing a verification attempt. A
// retry replays the same problem without repeating the mutation.
func CommittedFailure[T any](details problem.Body) Result[T] {
	return Result[T]{CommittedProblem: &Problem{Details: details}}
}

// SignupCountryShard is the number of the rows of a signup, which the column
// default gives them today. TEMPORARY(T18): a signup names the number of its
// data country.
const SignupCountryShard int32 = 1

// ShardOrZero reads the number of the account that a request without a session
// is about, from the result of a lookup by address or token. A request that
// matches no account uses 0 (CS-WRT-002).
func ShardOrZero(number int32, err error) (int32, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return number, err
}

// Recorded tells, without a lock, whether a committed answer exists for key.
// A handler reads another tenant before RunIdempotent only when it is false,
// so a replay never depends on that tenant. RunIdempotent still decides.
func Recorded(
	ctx context.Context, s IdempotencyServer,
	operation, bindingID string, key common.IdempotencyKey,
) (bool, error) {
	return sqlc.New(s.HandlerRuntime().DB).IdempotencyRecorded(
		ctx, sqlc.IdempotencyRecordedParams{
			Operation: operation, BindingID: bindingID,
			IdempotencyKey: string(key),
		})
}

// RunIdempotent commits work once, in a transaction that names countryShardID.
func RunIdempotent[T any](
	s IdempotencyServer, w http.ResponseWriter, r *http.Request,
	countryShardID int32, operation, bindingID string, key common.IdempotencyKey,
	request any, expiresAt time.Time,
	work func(*sqlc.Queries) (Result[T], *Problem, error),
) {
	idempotency.Run(
		s.HandlerRuntime(), w, r,
		idempotency.Request{
			Operation: operation, BindingID: bindingID, Key: key,
			Payload: request, ExpiresAt: expiresAt,
			CountryShardID: countryShardID,
		},
		idempotency.Cipher{
			Encrypt: s.EncryptIdempotency,
			Decrypt: s.DecryptIdempotency,
		},
		work,
	)
}

// LoginReplayWindow is how long a login response stays replayable for a repeat
// of the same request.
const LoginReplayWindow = 5 * time.Minute

// LoginReplayExpiresAt bounds the login replay window by the shortest session
// the portal issues. A replay record that outlived its session would hand a
// caller back a session token that no longer authenticates anything, which
// matters most under the very short session lifetimes the CI configuration
// deliberately runs with.
func LoginReplayExpiresAt(
	durations apiserver.SessionDurations, now time.Time,
) time.Time {
	expiresAt := now.Add(LoginReplayWindow)
	sessionExpiry := now.Add(durations.Shortest())
	if sessionExpiry.Before(expiresAt) {
		return sessionExpiry
	}
	return expiresAt
}
