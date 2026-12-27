package workers

import (
	"context"
	"math"

	"github.com/jackc/pgx/v5"

	"backend/internal/db/sqlc"
	"backend/internal/shardtx"
)

// noAccountShard is the country_shard of the rows that belong to no account.
const noAccountShard int32 = 0

// drainShards is the maxBatches of a job that runs until no number has more
// due rows. Such a job's batches remove or change the rows that they select,
// or walk past them with a cursor, so it ends.
const drainShards = math.MaxInt32

// shardWrite runs work with queries bound to a transaction that names number,
// and commits unless work fails.
type shardWrite[Q any] func(
	ctx context.Context, number int32, work func(Q) error,
) error

// poolWrite opens shardWrite's transactions on db. *sqlc.Queries must
// implement Q.
func poolWrite[Q any](db shardtx.Beginner) shardWrite[Q] {
	return func(ctx context.Context, number int32, work func(Q) error) error {
		return shardtx.Run(ctx, db, number, func(tx pgx.Tx) error {
			return work(any(sqlc.New(tx)).(Q))
		})
	}
}

// eachCountryShard is shardtx.EachShard, which the services that workers drive
// use too.
var eachCountryShard = shardtx.EachShard
