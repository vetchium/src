package shardtx

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Begin(ctx context.Context, pool *pgxpool.Pool, _ int32) (pgx.Tx, error) {
	return pool.BeginTx(ctx, pgx.TxOptions{})
}
