package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/shardkeys"
	"backend/internal/shardtx"
)

// ResultKeyPurpose names the credential subkey that encrypts stored
// outcomes; the API that sends and the workers that recover derive the same
// key for an owner type.
const ResultKeyPurpose = "federation-operation-result"

const (
	operationTTL              = 30 * 24 * time.Hour
	defaultFirstRecoveryDelay = 30 * time.Second
	recoveryBatchSize         = 100
	recoveryActorID           = "federation-commands"
)

// OwnerType is the kind of initiating principal, who alone may read the
// operation's status.
type OwnerType string

const (
	OwnerHubUser OwnerType = "hub_user"
	OwnerOrgUser OwnerType = "org_user"
)

type Owner struct {
	Type OwnerType
	ID   string
	// CountryShardID is the number of the initiating account, which the
	// operation's rows carry.
	CountryShardID int32
}

// Request is one cross-tenant write. The caller has already authorized its
// own user; the authority's Handler authorizes what it owns.
type Request struct {
	Kind      federationspec.CommandKind
	Authority Principal
	// AggregateID, Kind, and IdempotencyKey identify one operation: a repeat
	// replays it rather than sending a new command.
	AggregateID    string
	Owner          Owner
	IdempotencyKey common.IdempotencyKey
	// RequestDigest identifies the caller's request, so reusing its key for
	// a different request is a conflict even though Payload carries ids the
	// caller mints afresh on every call.
	RequestDigest []byte
	// Payload is the replayable logical command, a JSON object. Never put a
	// bearer secret in it.
	Payload any
	// Prepare is optional. Send calls it in the transaction that inserts a
	// new pending operation; a replay never calls it. A problem it returns
	// refuses the request and stores nothing.
	Prepare PrepareFunc
}

// ErrNothingToSend is what a Prepare hook returns when the state it locked
// already holds the result the command would produce. Send then stores no
// operation and sends no command, and answers StateSucceeded with no response.
var ErrNothingToSend = errors.New("federation command has nothing to send")

type State int

const (
	// StateSucceeded and StateFailed carry the authority's typed result or
	// deterministic problem in Outcome.Response.
	StateSucceeded State = iota + 1
	StateFailed
	// StatePending means the command may have been sent: answer 202 with a
	// PendingOperation.
	StatePending
	// StateUnavailable means routing or connection setup failed before
	// sending: answer a retryable 503. Nothing happened: the operation was
	// abandoned, so the same idempotency key starts a fresh send.
	StateUnavailable
)

type Outcome struct {
	OperationID pgtype.UUID
	State       State
	Response    Response
}

// ErrIdempotencyConflict reports an idempotency key reused by another owner
// or for a different request.
var ErrIdempotencyConflict = errors.New("federation operation idempotency key conflict")

type SenderConfig struct {
	Pool     *pgxpool.Pool
	TenantID string
	// Source names the process in audit events: hub-api, orgs-api, workers.
	Source   string
	Executor *Executor
	Relay    Relay
	// ResultKeys encrypt stored outcomes, one per owner type this process
	// sends or recovers for.
	ResultKeys map[OwnerType]shardkeys.Source
	Log        *slog.Logger
	// FirstRecoveryDelay keeps recovery off an operation while its sender
	// still makes the first attempt; zero means 30 seconds.
	FirstRecoveryDelay time.Duration
	Now                func() time.Time
}

// Sender drives commands from the initiating tenant: it keeps the operation
// ledger, executes in process when this tenant is the authority, and
// otherwise goes through the local mesh relay.
type Sender struct {
	config  SenderConfig
	queries *sqlc.Queries
}

func NewSender(config SenderConfig) *Sender {
	if config.Log == nil {
		config.Log = slog.New(slog.DiscardHandler)
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.FirstRecoveryDelay <= 0 {
		config.FirstRecoveryDelay = defaultFirstRecoveryDelay
	}
	return &Sender{config: config, queries: sqlc.New(config.Pool)}
}

type auditActor struct {
	actorType string
	actorID   string
}

// Send executes the command. An authority with the initiator's number runs in
// the transaction that creates the operation. For any other authority Send
// commits the pending operation, executes the command in process or through
// the relay, and then records the outcome. Replaying a request returns its
// stored outcome or drives its pending operation again.
//
//vetchium:multiple-commits commits the pending operation with the initiator's number before the authority's number or its tenant executes the command, then records the outcome with the initiator's number
func (s *Sender) Send(ctx context.Context, request Request) (Outcome, error) {
	if err := s.validate(request); err != nil {
		return Outcome{}, err
	}
	existing, err := s.queries.GetFederationOperationByIdempotency(ctx,
		sqlc.GetFederationOperationByIdempotencyParams{
			Kind: string(request.Kind), AggregateID: request.AggregateID,
			IdempotencyKey: string(request.IdempotencyKey),
		})
	if err == nil {
		return s.replay(ctx, existing, request)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Outcome{}, fmt.Errorf("find federation operation: %w", err)
	}
	payload, err := json.Marshal(request.Payload)
	if err != nil {
		return Outcome{}, fmt.Errorf("encode federation command payload: %w", err)
	}
	if !federationspec.IsJSONObject(payload) {
		return Outcome{}, fmt.Errorf("federation command payload is not an object")
	}
	operationID, err := dbvalue.NewUUID()
	if err != nil {
		return Outcome{}, err
	}
	commandID, err := dbvalue.NewUUID()
	if err != nil {
		return Outcome{}, err
	}
	now := s.config.Now()
	tx, err := shardtx.Begin(ctx, s.config.Pool, request.Owner.CountryShardID)
	if err != nil {
		return Outcome{}, fmt.Errorf("begin federation operation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	if _, err := q.DeleteExpiredFederationCommandOperation(ctx,
		sqlc.DeleteExpiredFederationCommandOperationParams{
			Kind: string(request.Kind), AggregateID: request.AggregateID,
			IdempotencyKey: string(request.IdempotencyKey),
			TenantID:       s.config.TenantID,
			ActorType:      string(request.Owner.Type),
			ActorID:        dbvalue.Text(request.Owner.ID),
			Source:         s.config.Source,
		}); err != nil {
		return Outcome{}, fmt.Errorf("delete expired federation operation: %w", err)
	}
	row, err := q.CreateFederationCommandOperation(ctx,
		sqlc.CreateFederationCommandOperationParams{
			OperationID: operationID, CommandID: commandID,
			Kind: string(request.Kind), AggregateID: request.AggregateID,
			OwnerPrincipalType: string(request.Owner.Type),
			OwnerPrincipalID:   request.Owner.ID,
			IdempotencyKey:     string(request.IdempotencyKey),
			RequestDigest:      request.RequestDigest, PayloadBytes: payload,
			NextAttemptAt: dbvalue.Timestamp(
				now.Add(s.config.FirstRecoveryDelay),
			),
			ExpiresAt: dbvalue.Timestamp(now.Add(operationTTL)),
			AuthorityPrincipalType: dbvalue.Text(
				string(request.Authority.Type),
			),
			AuthorityPrincipalDid: request.Authority.DID,
			TenantID:              s.config.TenantID, Source: s.config.Source,
		})
	if isIdempotencyRace(err) {
		_ = tx.Rollback(ctx)
		existing, err := s.queries.GetFederationOperationByIdempotency(ctx,
			sqlc.GetFederationOperationByIdempotencyParams{
				Kind: string(request.Kind), AggregateID: request.AggregateID,
				IdempotencyKey: string(request.IdempotencyKey),
			})
		if err != nil {
			return Outcome{}, fmt.Errorf("reload federation operation: %w", err)
		}
		return s.replay(ctx, existing, request)
	}
	if err != nil {
		return Outcome{}, fmt.Errorf("create federation operation: %w", err)
	}
	operation := sqlc.VetchiumFederationOperation(row)
	actor := auditActor{
		actorType: string(request.Owner.Type), actorID: request.Owner.ID,
	}
	command, err := s.command(operation)
	if err != nil {
		return Outcome{}, err
	}
	if request.Prepare != nil {
		details, err := request.Prepare(ctx, tx, operationID)
		if errors.Is(err, ErrNothingToSend) {
			return Outcome{State: StateSucceeded}, nil
		}
		if err != nil {
			return Outcome{}, fmt.Errorf("prepare federation operation: %w", err)
		}
		if details != nil {
			response, err := rejection(*details)
			if err != nil {
				return Outcome{}, err
			}
			return Outcome{State: StateFailed, Response: response}, nil
		}
	}
	number, err := s.inProcess(ctx, q, operation, command.Authority)
	if err != nil {
		return Outcome{}, err
	}
	// An authority with the initiator's number executes in this transaction,
	// so the operation is created and resolved together and never left
	// pending.
	if number == operation.CountryShardID {
		response, err := s.config.Executor.executeInTx(
			ctx, tx, command, initiatorVerified,
		)
		switch {
		case errors.Is(err, ErrMisdirected):
			number = 0
		case err != nil:
			return Outcome{}, err
		default:
			outcome, err := s.resolve(ctx, tx, operation, command, response, actor)
			if err != nil {
				return Outcome{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return Outcome{}, fmt.Errorf("commit federation operation: %w", err)
			}
			return outcome, nil
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Outcome{}, fmt.Errorf("commit federation operation: %w", err)
	}
	return s.deliver(ctx, operation, command, number, actor, true)
}

// Known reports whether an operation exists for the request's kind,
// aggregate, and idempotency key, so a caller can let a replay through to its
// stored outcome instead of judging it afresh: what a pre-send check refused
// now may have been sent before.
func (s *Sender) Known(
	ctx context.Context, kind federationspec.CommandKind, aggregateID string,
	key common.IdempotencyKey,
) (bool, error) {
	_, err := s.queries.GetFederationOperationByIdempotency(ctx,
		sqlc.GetFederationOperationByIdempotencyParams{
			Kind: string(kind), AggregateID: aggregateID,
			IdempotencyKey: string(key),
		})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find federation operation: %w", err)
	}
	return true, nil
}

// Recover re-drives one batch of due pending operations of every kind for
// each number (CS-WRT-005). Each attempt is recorded, with backoff, before it
// is sent, so an unreachable authority never holds the front of the queue. It
// returns how many it resolved.
//
//vetchium:multiple-commits commits each operation's attempt before contacting its authority tenant
func (s *Sender) Recover(ctx context.Context) (int, error) {
	numbers, err := s.queries.ListRecoverableFederationCommandShards(ctx)
	if err != nil {
		return 0, fmt.Errorf("list due federation command shards: %w", err)
	}
	resolved := 0
	err = shardtx.EachShard(ctx, numbers, len(numbers),
		func(number int32) (bool, error) {
			count, err := s.recoverShard(ctx, number)
			resolved += count
			return false, err
		})
	return resolved, err
}

//vetchium:multiple-commits commits each operation's attempt before contacting its authority tenant
func (s *Sender) recoverShard(
	ctx context.Context, number int32,
) (int, error) {
	operations, err := s.queries.ListRecoverableFederationCommands(
		ctx, sqlc.ListRecoverableFederationCommandsParams{
			CountryShardID: number, BatchSize: recoveryBatchSize,
		},
	)
	if err != nil {
		return 0, fmt.Errorf("list recoverable federation commands: %w", err)
	}
	actor := auditActor{actorType: "worker", actorID: recoveryActorID}
	resolved := 0
	var failures []error
	for _, operation := range operations {
		updated, err := s.recordAttempt(ctx, operation,
			"federation command outcome unknown", actor)
		if err != nil {
			failures = append(failures, fmt.Errorf(
				"record federation operation %s attempt: %w",
				dbvalue.FormatUUID(operation.OperationID), err,
			))
			continue
		}
		if updated != 1 {
			continue
		}
		outcome, err := s.drive(ctx, operation, actor)
		if err != nil {
			failures = append(failures, fmt.Errorf(
				"recover federation operation %s: %w",
				dbvalue.FormatUUID(operation.OperationID), err,
			))
			continue
		}
		if outcome.State == StateSucceeded || outcome.State == StateFailed {
			resolved++
		}
	}
	return resolved, errors.Join(failures...)
}

// recordAttempt returns 0 when the operation is no longer pending.
func (s *Sender) recordAttempt(
	ctx context.Context, operation sqlc.VetchiumFederationOperation,
	reason string, actor auditActor,
) (int64, error) {
	return shardtx.Statement(ctx, s.config.Pool, operation.CountryShardID,
		func(q *sqlc.Queries) (int64, error) {
			return q.RecordFederationOperationRetry(ctx,
				sqlc.RecordFederationOperationRetryParams{
					OperationID: operation.OperationID, LastError: reason,
					TenantID: s.config.TenantID, ActorType: actor.actorType,
					ActorID: dbvalue.Text(actor.actorID),
					Source:  s.config.Source,
				})
		})
}

func (s *Sender) validate(request Request) error {
	if !federationspec.IsCommandKind(request.Kind) ||
		!request.Authority.valid() || request.AggregateID == "" ||
		(request.Owner.Type != OwnerHubUser &&
			request.Owner.Type != OwnerOrgUser) ||
		request.Owner.ID == "" || request.Owner.CountryShardID <= 0 ||
		!common.IsIdempotencyKey(request.IdempotencyKey) ||
		len(request.RequestDigest) != 32 {
		return fmt.Errorf("invalid federation command request for %q", request.Kind)
	}
	if _, ok := s.config.ResultKeys[request.Owner.Type]; !ok {
		return fmt.Errorf("no federation result key for %s owners", request.Owner.Type)
	}
	return nil
}

func (s *Sender) replay(
	ctx context.Context, operation sqlc.VetchiumFederationOperation,
	request Request,
) (Outcome, error) {
	if operation.TargetAuthority != "tenant" ||
		operation.OwnerPrincipalType != string(request.Owner.Type) ||
		operation.OwnerPrincipalID != request.Owner.ID ||
		!bytes.Equal(operation.RequestDigest, request.RequestDigest) {
		return Outcome{}, ErrIdempotencyConflict
	}
	if operation.State != sqlc.VetchiumFederationOperationStatePending {
		return s.stored(ctx, operation)
	}
	actor := auditActor{
		actorType: string(request.Owner.Type), actorID: request.Owner.ID,
	}
	// Recorded before sending, like a recovery attempt, so the sender's
	// first attempt can no longer abandon an operation this one may send.
	updated, err := s.recordAttempt(ctx, operation,
		"federation command replayed while pending", actor)
	if err != nil {
		return Outcome{}, fmt.Errorf("record federation operation attempt: %w", err)
	}
	if updated != 1 {
		current, err := s.queries.GetFederationOperation(ctx, operation.OperationID)
		if err != nil {
			return Outcome{}, fmt.Errorf("reload federation operation: %w", err)
		}
		return s.stored(ctx, current)
	}
	return s.drive(ctx, operation, actor)
}

// inProcess is the authority's number when the command runs in this process:
// this tenant's copy of the table gives it the number of the sending account
// and that of the authority. Else it is 0, and the relay routes the command
// (CS-MSG-001). The sender never loads the table for this: a command inside one
// tenant must not depend on the directory.
func (s *Sender) inProcess(
	ctx context.Context, q *sqlc.Queries,
	operation sqlc.VetchiumFederationOperation, authority Principal,
) (int32, error) {
	number, err := s.config.Executor.localShard(ctx, q, authority)
	if err != nil {
		return 0, fmt.Errorf("locate federation command authority: %w", err)
	}
	if !s.config.Executor.holds(operation.CountryShardID) {
		return 0, nil
	}
	return number, nil
}

// drive attempts a pending operation where the authority now is: in one
// transaction when it has the operation's number, else as deliver does.
//
//vetchium:multiple-commits the authority's number or tenant commits the command before the initiator's number records its outcome
func (s *Sender) drive(
	ctx context.Context, operation sqlc.VetchiumFederationOperation,
	actor auditActor,
) (Outcome, error) {
	command, err := s.command(operation)
	if err != nil {
		return Outcome{}, err
	}
	number, err := s.inProcess(ctx, s.queries, operation, command.Authority)
	if err != nil {
		return Outcome{}, err
	}
	if number != operation.CountryShardID {
		return s.deliver(ctx, operation, command, number, actor, false)
	}
	tx, err := shardtx.Begin(ctx, s.config.Pool, operation.CountryShardID)
	if err != nil {
		return Outcome{}, fmt.Errorf("begin federation operation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	response, err := s.config.Executor.executeInTx(
		ctx, tx, command, initiatorVerified,
	)
	if errors.Is(err, ErrMisdirected) {
		_ = tx.Rollback(ctx)
		return s.deliver(ctx, operation, command, 0, actor, false)
	}
	if err != nil {
		return Outcome{}, err
	}
	outcome, err := s.resolve(ctx, tx, operation, command, response, actor)
	if err != nil {
		return Outcome{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Outcome{}, fmt.Errorf("commit federation operation: %w", err)
	}
	return outcome, nil
}

// deliver executes a committed pending operation while no transaction is
// open: in process for an authority with another number in this tenant, whose
// number is then given, else through the relay. Both answer alike, so one
// protocol of states, recovery, and abandon serves them. first marks the
// sender's own attempt right after creating the operation, the only one that
// may abandon it.
func (s *Sender) deliver(
	ctx context.Context, operation sqlc.VetchiumFederationOperation,
	command Command, number int32, actor auditActor, first bool,
) (Outcome, error) {
	var response Response
	var err error
	if number != 0 {
		response, err = s.config.Executor.Execute(ctx, command)
	} else {
		response, err = s.config.Relay.Execute(ctx, wireRequest(command))
	}
	if errors.Is(err, ErrNotSent) {
		s.config.Log.Warn("federation command not sent",
			"event", "federation_command_not_sent",
			"operationID", dbvalue.FormatUUID(operation.OperationID),
			"kind", operation.Kind, "error", err)
		if first && s.abandon(ctx, operation, command, actor) {
			return Outcome{
				OperationID: operation.OperationID, State: StateUnavailable,
			}, nil
		}
		// An earlier or concurrent attempt may have been sent.
		return Outcome{
			OperationID: operation.OperationID, State: StatePending,
		}, nil
	}
	if err != nil {
		s.config.Log.Warn("federation command outcome unknown",
			"event", "federation_command_pending",
			"operationID", dbvalue.FormatUUID(operation.OperationID),
			"kind", operation.Kind, "error", err)
		return Outcome{
			OperationID: operation.OperationID, State: StatePending,
		}, nil
	}
	return s.resolveStandalone(ctx, operation, command, response, actor)
}

// abandon removes an operation that was certainly never sent, releasing its
// idempotency key, so the retryable answer means nothing happened. It fails
// when another attempt was recorded, which may have sent the command.
func (s *Sender) abandon(
	ctx context.Context, operation sqlc.VetchiumFederationOperation,
	command Command, actor auditActor,
) bool {
	removed, err := s.abandonInTx(ctx, operation, command, actor)
	if err != nil {
		s.config.Log.Warn("federation operation not abandoned",
			"event", "federation_command_abandon_failed",
			"operationID", dbvalue.FormatUUID(operation.OperationID),
			"kind", operation.Kind, "error", err)
		return false
	}
	return removed
}

// abandonInTx deletes the operation and settles it in one transaction, so a
// failed settle leaves the operation pending.
func (s *Sender) abandonInTx(
	ctx context.Context, operation sqlc.VetchiumFederationOperation,
	command Command, actor auditActor,
) (bool, error) {
	tx, err := shardtx.Begin(ctx, s.config.Pool, operation.CountryShardID)
	if err != nil {
		return false, fmt.Errorf("begin federation abandon: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	removed, err := sqlc.New(tx).AbandonUnsentFederationOperation(ctx,
		sqlc.AbandonUnsentFederationOperationParams{
			OperationID: operation.OperationID, TenantID: s.config.TenantID,
			ActorType: actor.actorType, ActorID: dbvalue.Text(actor.actorID),
			Source: s.config.Source,
		})
	if err != nil || removed != 1 {
		return false, err
	}
	if err := s.config.Executor.settle(ctx, tx, command, operation.OperationID,
		Outcome{
			OperationID: operation.OperationID, State: StateUnavailable,
		}); err != nil {
		return false, fmt.Errorf("settle abandoned federation operation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit federation abandon: %w", err)
	}
	return true, nil
}

// resolve records a definite outcome. If another driver already resolved
// the operation, its stored outcome wins and settle does not run again; both
// came from the same command result at the authority.
func (s *Sender) resolve(
	ctx context.Context, tx pgx.Tx,
	operation sqlc.VetchiumFederationOperation, command Command,
	response Response, actor auditActor,
) (Outcome, error) {
	q := sqlc.New(tx)
	keys, ok := s.config.ResultKeys[OwnerType(operation.OwnerPrincipalType)]
	if !ok {
		return Outcome{}, fmt.Errorf(
			"no federation result key for %s owners", operation.OwnerPrincipalType,
		)
	}
	key, err := keys.Subkey(ctx, operation.CountryShardID, ResultKeyPurpose)
	if err != nil {
		return Outcome{}, err
	}
	ciphertext, err := credentials.Encrypt(key, response.Body)
	if err != nil {
		return Outcome{}, err
	}
	state := StateFailed
	operationState := sqlc.VetchiumFederationOperationStateFailed
	if response.succeeded() {
		state = StateSucceeded
		operationState = sqlc.VetchiumFederationOperationStateSucceeded
	}
	_, err = q.ResolveFederationOperation(ctx,
		sqlc.ResolveFederationOperationParams{
			OperationID: operation.OperationID, State: operationState,
			ResponseStatus: pgtype.Int4{
				Int32: int32(response.Status), Valid: true,
			},
			ResponseCiphertext: ciphertext, TenantID: s.config.TenantID,
			ActorType: actor.actorType, ActorID: dbvalue.Text(actor.actorID),
			Source: s.config.Source,
		})
	if errors.Is(err, pgx.ErrNoRows) {
		current, err := q.GetFederationOperation(ctx, operation.OperationID)
		if err != nil {
			return Outcome{}, fmt.Errorf("reload federation operation: %w", err)
		}
		return s.stored(ctx, current)
	}
	if err != nil {
		return Outcome{}, fmt.Errorf("resolve federation operation: %w", err)
	}
	outcome := Outcome{
		OperationID: operation.OperationID, State: state, Response: response,
	}
	if err := s.config.Executor.settle(ctx, tx, command,
		operation.OperationID, outcome); err != nil {
		return Outcome{}, fmt.Errorf("settle federation operation: %w", err)
	}
	return outcome, nil
}

// resolveStandalone resolves in its own transaction, for an outcome that came
// back over the relay.
func (s *Sender) resolveStandalone(
	ctx context.Context, operation sqlc.VetchiumFederationOperation,
	command Command, response Response, actor auditActor,
) (Outcome, error) {
	tx, err := shardtx.Begin(ctx, s.config.Pool, operation.CountryShardID)
	if err != nil {
		return Outcome{}, fmt.Errorf("begin federation resolve: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	outcome, err := s.resolve(ctx, tx, operation, command, response, actor)
	if err != nil {
		return Outcome{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Outcome{}, fmt.Errorf("commit federation resolve: %w", err)
	}
	return outcome, nil
}

func (s *Sender) stored(
	ctx context.Context, operation sqlc.VetchiumFederationOperation,
) (Outcome, error) {
	if operation.State == sqlc.VetchiumFederationOperationStatePending {
		return Outcome{OperationID: operation.OperationID, State: StatePending}, nil
	}
	keys, ok := s.config.ResultKeys[OwnerType(operation.OwnerPrincipalType)]
	if !ok {
		return Outcome{}, fmt.Errorf(
			"no federation result key for %s owners", operation.OwnerPrincipalType,
		)
	}
	key, err := keys.StoredSubkey(
		ctx, operation.CountryShardID, ResultKeyPurpose,
	)
	if err != nil {
		return Outcome{}, err
	}
	body, err := credentials.Decrypt(key, operation.ResponseCiphertext)
	if err != nil {
		return Outcome{}, fmt.Errorf("decrypt federation outcome: %w", err)
	}
	state := StateFailed
	if operation.State == sqlc.VetchiumFederationOperationStateSucceeded {
		state = StateSucceeded
	}
	return Outcome{
		OperationID: operation.OperationID, State: state,
		Response: Response{
			Status: int(operation.ResponseStatus.Int32), Body: body,
		},
	}, nil
}

func (s *Sender) command(operation sqlc.VetchiumFederationOperation) (Command, error) {
	if operation.TargetAuthority != "tenant" ||
		!operation.AuthorityPrincipalType.Valid ||
		!operation.AuthorityPrincipalDid.Valid {
		return Command{}, fmt.Errorf("federation operation %s is not a tenant command",
			dbvalue.FormatUUID(operation.OperationID))
	}
	return Command{
		CommandID: operation.CommandID, CorrelationID: operation.OperationID,
		SourceTenantID:          s.config.TenantID,
		InitiatorCountryShardID: operation.CountryShardID,
		Kind:                    federationspec.CommandKind(operation.Kind),
		Authority: Principal{
			Type: directoryspec.PrincipalType(
				operation.AuthorityPrincipalType.String,
			),
			DID: operation.AuthorityPrincipalDid,
		},
		AggregateID: operation.AggregateID, Payload: operation.PayloadBytes,
	}, nil
}

func isIdempotencyRace(err error) bool {
	var databaseError *pgconn.PgError
	return errors.As(err, &databaseError) &&
		databaseError.Code == "23505" &&
		databaseError.ConstraintName == "federation_operations_idempotency_key"
}
