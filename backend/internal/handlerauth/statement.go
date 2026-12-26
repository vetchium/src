package handlerauth

import (
	"context"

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
	runtime := s.HandlerRuntime()
	// Handler unit tests use a query stub without a pool.
	if runtime.DB == nil {
		return write(s.HandlerQueries())
	}
	return shardtx.Statement(ctx, runtime.DB, countryShardID,
		func(q *sqlc.Queries) (T, error) { return write(q) })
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
