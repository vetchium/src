// Package shardtx opens the transactions that write the tenant database. Each
// one names the country_shard of the rows that it writes (CS-WRT-001).
package shardtx

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"

	"backend/internal/db/sqlc"
)

// Beginner is a tenant pool or one of its connections.
type Beginner interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

// Begin opens a transaction that names number. 0 is for rows that belong to no
// account.
func Begin(ctx context.Context, db Beginner, number int32) (pgx.Tx, error) {
	return begin(ctx, db, "BEGIN; SELECT vetchium.use_country_shard("+
		strconv.FormatInt(int64(number), 10)+")")
}

// begin sends both statements in one round trip. pgx closes a connection whose
// begin query fails, so a failed second statement leaves no open transaction on
// a pooled connection.
func begin(ctx context.Context, db Beginner, query string) (pgx.Tx, error) {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{BeginQuery: query})
	if err != nil {
		return nil, fmt.Errorf("begin country shard transaction: %w", err)
	}
	return tx, nil
}

// Run commits what work wrote in a transaction that names number, unless work
// fails.
func Run(
	ctx context.Context, db Beginner, number int32, work func(pgx.Tx) error,
) error {
	tx, err := Begin(ctx, db, number)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Use names number for the rows that follow in tx, which already names another.
// Only a transaction that writes the rows of two accounts needs it.
func Use(ctx context.Context, tx pgx.Tx, number int32) error {
	if _, err := tx.Exec(
		ctx, "SELECT vetchium.use_country_shard($1)", number,
	); err != nil {
		return fmt.Errorf("name country shard: %w", err)
	}
	return nil
}

// Statement runs one write query in a transaction that names number, with the
// outcome that the statement would have on its own: a query that returns no
// row still commits what it wrote.
func Statement[T any](
	ctx context.Context, db Beginner, number int32,
	write func(*sqlc.Queries) (T, error),
) (T, error) {
	var zero T
	tx, err := Begin(ctx, db, number)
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
