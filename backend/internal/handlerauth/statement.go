package handlerauth

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"backend/internal/db/sqlc"
	"backend/internal/shardtx"
)

// Statement runs one write query in a transaction that names countryShardID,
// with the outcome that the statement would have on its own: a query that
// returns no row still commits what it wrote.
func Statement[T any](
	ctx context.Context, s QueryServer, countryShardID int32,
	write func(sqlc.Querier) (T, error),
) (T, error) {
	var zero T
	runtime := s.HandlerRuntime()
	// Handler unit tests use a query stub without a pool.
	if runtime.DB == nil {
		return write(s.HandlerQueries())
	}
	tx, err := shardtx.Begin(ctx, runtime.DB, countryShardID)
	if err != nil {
		return zero, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	result, writeErr := write(sqlc.New(tx))
	if writeErr != nil && !errors.Is(writeErr, pgx.ErrNoRows) {
		return zero, writeErr
	}
	if err := tx.Commit(ctx); err != nil {
		return zero, err
	}
	return result, writeErr
}

// Exec is Statement for a query that returns nothing.
func Exec(
	ctx context.Context, s QueryServer, countryShardID int32,
	write func(sqlc.Querier) error,
) error {
	_, err := Statement(ctx, s, countryShardID,
		func(q sqlc.Querier) (struct{}, error) { return struct{}{}, write(q) })
	return err
}
