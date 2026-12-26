// Package shardtx opens the transactions that write the tenant database. Each
// one names the country_shard of the rows that it writes (CS-WRT-001).
package shardtx

import (
	"context"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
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
