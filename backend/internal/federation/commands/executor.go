package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vetchium/src/typespec/problem"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/msgcheck"
	"backend/internal/shardtx"
)

// Locator decides whether this tenant homes a principal. CountryShard is the
// principal's number here, or 0 for a principal that another tenant homes.
type Locator interface {
	CountryShard(context.Context, *sqlc.Queries, Principal) (int32, error)
}

// DatabaseLocator treats a principal row in this tenant's database as proof
// that this tenant is its home.
type DatabaseLocator struct{}

func (DatabaseLocator) CountryShard(
	ctx context.Context, q *sqlc.Queries, principal Principal,
) (int32, error) {
	return q.GetLocalFederationPrincipalShard(ctx,
		sqlc.GetLocalFederationPrincipalShardParams{
			PrincipalType: string(principal.Type),
			PrincipalDid:  principal.DID,
		})
}

type ExecutorConfig struct {
	Pool     *pgxpool.Pool
	TenantID string
	Registry *Registry
	// Locator defaults to DatabaseLocator.
	Locator Locator
	// Directory and Shards check the numbers of a command from another tenant.
	// Only mesh-api, which receives such commands, needs them.
	Directory msgcheck.Directory
	Shards    msgcheck.Table
}

// Executor runs commands at their authority and keeps the command-result
// ledger, so each command id executes once and replays its stored outcome.
type Executor struct {
	pool      *pgxpool.Pool
	tenantID  string
	registry  *Registry
	locator   Locator
	directory msgcheck.Directory
	shards    msgcheck.Table
}

func NewExecutor(config ExecutorConfig) *Executor {
	locator := config.Locator
	if locator == nil {
		locator = DatabaseLocator{}
	}
	return &Executor{
		pool: config.Pool, tenantID: config.TenantID,
		registry: config.Registry, locator: locator,
		directory: config.Directory, shards: config.Shards,
	}
}

// Execute runs command in its own transaction, which names the authority's
// number. The numbers of a command from another tenant are checked first, so
// no transaction is held across a directory call.
func (e *Executor) Execute(ctx context.Context, command Command) (Response, error) {
	verified, err := e.checkRemote(ctx, command)
	if err != nil {
		return Response{}, err
	}
	// An authority that is not homed here has the number 0; such a command
	// writes nothing.
	number, err := e.locator.CountryShard(ctx, sqlc.New(e.pool), command.Authority)
	if err != nil {
		return Response{}, fmt.Errorf("locate federation command authority: %w", err)
	}
	tx, err := shardtx.Begin(ctx, e.pool, number)
	if err != nil {
		return Response{}, fmt.Errorf("begin federation command: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	response, err := e.executeInTx(ctx, tx, command, verified)
	if err != nil {
		return Response{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Response{}, fmt.Errorf("commit federation command: %w", err)
	}
	return response, nil
}

// checkRemote checks the numbers of a command from another tenant
// (CS-MSG-002 and CS-MSG-003). It returns ErrMisdirected for a destination
// number that this tenant does not hold, and false when the sending account is
// not one of the calling tenant. A command from this tenant is checked against
// the local database in its transaction instead.
func (e *Executor) checkRemote(
	ctx context.Context, command Command,
) (bool, error) {
	if command.SourceTenantID == e.tenantID {
		return true, nil
	}
	checker := msgcheck.New(e.shards, e.directory)
	held, err := checker.Holds(
		ctx, command.AuthorityCountryShardID, e.tenantID,
	)
	if err != nil {
		return false, err
	}
	if !held {
		return false, ErrMisdirected
	}
	held, err = checker.Holds(
		ctx, command.InitiatorCountryShardID, command.SourceTenantID,
	)
	if err != nil || !held {
		return false, err
	}
	entry, ok := e.registry.registration(command.Kind)
	if !ok {
		return true, nil
	}
	initiator, ok := entry.initiator(command)
	if !ok || !initiator.valid() {
		return true, nil
	}
	return checker.HasNumber(
		ctx, initiator.Type, initiator.DID, command.InitiatorCountryShardID,
	)
}

// executeInTx returns ErrMisdirected before writing anything, so a sender
// may keep tx and route the command elsewhere. verified is checkRemote's
// answer and has no meaning for a command from this tenant. It leaves tx naming
// the authority's number.
func (e *Executor) executeInTx(
	ctx context.Context, tx pgx.Tx, command Command, verified bool,
) (Response, error) {
	command.TenantID = e.tenantID
	if !command.Authority.valid() {
		return Response{}, fmt.Errorf("invalid federation command authority")
	}
	q := sqlc.New(tx)
	remote := command.SourceTenantID != e.tenantID
	if !remote && command.AuthorityCountryShardID == 0 {
		number, err := e.locator.CountryShard(ctx, q, command.Authority)
		if err != nil {
			return Response{}, fmt.Errorf("locate federation command authority: %w", err)
		}
		if number == 0 {
			return Response{}, ErrMisdirected
		}
		command.AuthorityCountryShardID = number
	}
	// Serializes duplicate deliveries of one command, so the ledger read
	// below sees any concurrent first execution.
	if err := q.LockIdempotency(ctx,
		"federation-command:"+dbvalue.FormatUUID(command.CommandID)); err != nil {
		return Response{}, fmt.Errorf("lock federation command: %w", err)
	}
	commandDigest, err := digest(command)
	if err != nil {
		return Response{}, err
	}
	stored, err := q.GetFederationCommandResult(ctx, command.CommandID)
	if err == nil {
		// A stored result is only for the tenant that holds the source number.
		if remote && !verified {
			return rejection(federationproblem.InitiatorMismatchError)
		}
		if stored.SourceCountryShardID != command.InitiatorCountryShardID ||
			stored.Kind != string(command.Kind) ||
			stored.AggregateID != command.AggregateID ||
			!bytes.Equal(stored.RequestDigest, commandDigest) {
			return Response{}, ErrCommandConflict
		}
		return Response{
			Status: int(stored.ResponseStatus), Body: stored.ResponseBody,
		}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Response{}, fmt.Errorf("read federation command result: %w", err)
	}
	number, err := e.locator.CountryShard(ctx, q, command.Authority)
	if err != nil {
		return Response{}, fmt.Errorf("locate federation command authority: %w", err)
	}
	if number == 0 || number != command.AuthorityCountryShardID {
		return Response{}, ErrMisdirected
	}
	entry, ok := e.registry.registration(command.Kind)
	if !ok {
		return Response{}, ErrUnsupportedKind
	}
	var response Response
	initiator, ok := entry.initiator(command)
	switch {
	case remote && !verified:
		response, err = rejection(federationproblem.InitiatorMismatchError)
	case !ok || !initiator.valid():
		details := problem.ValidationFailedError
		details.Fields = []string{"payload"}
		response, err = rejection(details)
	default:
		homed := remote
		if !remote {
			var local int32
			local, err = e.locator.CountryShard(ctx, q, initiator)
			if err != nil {
				return Response{}, fmt.Errorf(
					"locate federation command initiator: %w", err)
			}
			homed = local != 0 && local == command.InitiatorCountryShardID
		}
		if !homed {
			response, err = rejection(federationproblem.InitiatorMismatchError)
			break
		}
		// TEMPORARY(T32): a sender's transaction named the initiator's
		// number until here.
		if err := shardtx.Use(ctx, tx, number); err != nil {
			return Response{}, err
		}
		response, err = runHandler(ctx, tx, entry.handler, command)
	}
	if err != nil {
		return Response{}, err
	}
	// TEMPORARY(T32): a handler that wrote a second local account's rows left
	// its number named.
	if err := shardtx.Use(ctx, tx, number); err != nil {
		return Response{}, err
	}
	if _, err := q.RecordFederationCommandResult(ctx,
		sqlc.RecordFederationCommandResultParams{
			CommandID:            command.CommandID,
			SourceCountryShardID: command.InitiatorCountryShardID,
			Kind:                 string(command.Kind), AggregateID: command.AggregateID,
			RequestDigest: commandDigest, ResponseStatus: int32(response.Status),
			ResponseBody: response.Body,
		}); err != nil {
		return Response{}, fmt.Errorf("record federation command result: %w", err)
	}
	return response, nil
}

// settle runs the kind's SettleFunc, if any, in tx.
func (e *Executor) settle(
	ctx context.Context, tx pgx.Tx, command Command, operationID pgtype.UUID,
	outcome Outcome,
) error {
	entry, ok := e.registry.registration(command.Kind)
	if !ok || entry.settle == nil {
		return nil
	}
	return entry.settle(ctx, tx, command, operationID, outcome)
}

func rejection(details problem.Details) (Response, error) {
	body, err := json.Marshal(details)
	if err != nil {
		return Response{}, fmt.Errorf("encode federation command rejection: %w", err)
	}
	return Response{Status: details.Status, Body: body}, nil
}

// runHandler keeps the handler's writes only for a success; a rejection's
// writes roll back with its savepoint while the ledger still records it.
func runHandler(
	ctx context.Context, tx pgx.Tx, handler Handler, command Command,
) (Response, error) {
	savepoint, err := tx.Begin(ctx)
	if err != nil {
		return Response{}, fmt.Errorf("begin federation command handler: %w", err)
	}
	defer func() { _ = savepoint.Rollback(ctx) }()
	result, err := handler(ctx, savepoint, command)
	if err != nil {
		return Response{}, fmt.Errorf("federation command %s: %w", command.Kind, err)
	}
	success := result.status >= http.StatusOK &&
		result.status < http.StatusMultipleChoices
	rejection := result.status >= http.StatusBadRequest &&
		result.status < http.StatusInternalServerError
	if !success && !rejection {
		return Response{}, fmt.Errorf(
			"federation command %s returned status %d", command.Kind, result.status,
		)
	}
	body, err := json.Marshal(result.body)
	if err != nil {
		return Response{}, fmt.Errorf("encode federation command result: %w", err)
	}
	if success {
		if err := savepoint.Commit(ctx); err != nil {
			return Response{}, fmt.Errorf("release federation command handler: %w", err)
		}
	}
	return Response{Status: result.status, Body: body}, nil
}
