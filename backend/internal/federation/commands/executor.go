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

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/problem"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/msgcheck"
	"backend/internal/shardtx"
)

// Locator finds a principal in this tenant's database. CountryShard is the
// number of its row, or 0 when there is no row. A row does not prove that the
// number is still here: the executor also asks the table.
type Locator interface {
	CountryShard(context.Context, *sqlc.Queries, Principal) (int32, error)
}

// DatabaseLocator reads the number of a principal's own row.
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
	// Shards tells which tenant holds a number. Every process needs it: an
	// executor without it takes no number as held.
	Shards msgcheck.Table
	// Directory proves the number of the sending account of a command from
	// another tenant. Only mesh-api, which receives such commands, needs it.
	Directory msgcheck.Directory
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

// holds reports whether this tenant's copy of the table gives it number. It
// never loads the table: the sender asks before it runs a command in process,
// and that must not depend on the directory.
func (e *Executor) holds(number int32) bool {
	if e.shards == nil {
		return false
	}
	tenant, known := e.shards.Tenant(directoryspec.CountryShardID(number))
	return known && string(tenant) == e.tenantID
}

// localShard is principal's number when this tenant has its row and its copy
// of the table gives it that number, else 0. A row of a number that left this
// tenant is dead (CS-MSG-001).
func (e *Executor) localShard(
	ctx context.Context, q *sqlc.Queries, principal Principal,
) (int32, error) {
	number, err := e.locator.CountryShard(ctx, q, principal)
	if err != nil || !e.holds(number) {
		return 0, err
	}
	return number, nil
}

// initiatorCheck is what checkNumbers learned about the sending account.
type initiatorCheck int

const (
	// initiatorVerified: the calling tenant holds the source number, and the
	// account has it.
	initiatorVerified initiatorCheck = iota + 1
	// initiatorNotHeld: the calling tenant does not hold the source number.
	// The refusal is not recorded, so the tenant that holds the number can
	// still run the same command.
	initiatorNotHeld
	// initiatorWithoutNumber: the account does not have the number, which no
	// later attempt changes, so the refusal is recorded.
	initiatorWithoutNumber
)

// Execute runs command in its own transaction, which names the authority's
// number. The numbers of the command are checked first, so no transaction is
// held across a directory call. An error that wraps ErrNotSent means that
// nothing ran.
func (e *Executor) Execute(ctx context.Context, command Command) (Response, error) {
	check, err := e.checkNumbers(ctx, command)
	if err != nil {
		return Response{}, err
	}
	// An authority that is not homed here has the number 0; such a command
	// writes nothing.
	number, err := e.localShard(ctx, sqlc.New(e.pool), command.Authority)
	if err != nil {
		return Response{}, fmt.Errorf(
			"locate federation command authority: %w: %w", ErrNotSent, err)
	}
	tx, err := shardtx.Begin(ctx, e.pool, number)
	if err != nil {
		return Response{}, fmt.Errorf(
			"begin federation command: %w: %w", ErrNotSent, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	response, err := e.executeInTx(ctx, tx, command, check)
	if err != nil {
		return Response{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Response{}, fmt.Errorf("commit federation command: %w", err)
	}
	return response, nil
}

// checkNumbers checks the numbers of a command (CS-MSG-002 and CS-MSG-003).
// It returns ErrMisdirected for a destination number of a command from another
// tenant that this tenant does not hold. For a command of this tenant it
// checks only that the sending number is still here; the transaction checks
// the rest against the local database.
func (e *Executor) checkNumbers(
	ctx context.Context, command Command,
) (initiatorCheck, error) {
	checker := msgcheck.New(e.shards, e.directory)
	if command.SourceTenantID == e.tenantID {
		held, err := checker.Holds(
			ctx, command.InitiatorCountryShardID, e.tenantID,
		)
		if err != nil {
			return 0, err
		}
		if !held {
			return initiatorNotHeld, nil
		}
		return initiatorVerified, nil
	}
	held, err := checker.Holds(
		ctx, command.AuthorityCountryShardID, e.tenantID,
	)
	if err != nil {
		return 0, err
	}
	if !held {
		return 0, ErrMisdirected
	}
	held, err = checker.Holds(
		ctx, command.InitiatorCountryShardID, command.SourceTenantID,
	)
	if err != nil {
		return 0, err
	}
	if !held {
		return initiatorNotHeld, nil
	}
	entry, ok := e.registry.registration(command.Kind)
	if !ok {
		return initiatorVerified, nil
	}
	initiator, ok := entry.initiator(command)
	if !ok || !initiator.valid() {
		return initiatorVerified, nil
	}
	numbered, err := checker.HasNumber(
		ctx, initiator.Type, initiator.DID, command.InitiatorCountryShardID,
	)
	if err != nil {
		return 0, err
	}
	if !numbered {
		return initiatorWithoutNumber, nil
	}
	return initiatorVerified, nil
}

// executeInTx writes only rows of the authority's number, which tx must name.
// It returns ErrMisdirected before writing anything, so a sender may keep tx
// and route the command elsewhere. check is checkNumbers' answer; a sender that
// runs its own command passes initiatorVerified after it saw both numbers held.
func (e *Executor) executeInTx(
	ctx context.Context, tx pgx.Tx, command Command, check initiatorCheck,
) (Response, error) {
	command.TenantID = e.tenantID
	if !command.Authority.valid() {
		return Response{}, fmt.Errorf("invalid federation command authority")
	}
	q := sqlc.New(tx)
	remote := command.SourceTenantID != e.tenantID
	if !remote && command.AuthorityCountryShardID == 0 {
		number, err := e.localShard(ctx, q, command.Authority)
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
		if check != initiatorVerified {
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
	number, err := e.localShard(ctx, q, command.Authority)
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
	case check == initiatorNotHeld:
		return rejection(federationproblem.InitiatorMismatchError)
	case check == initiatorWithoutNumber:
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
		response, err = runHandler(ctx, tx, entry.handler, command)
	}
	if err != nil {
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
