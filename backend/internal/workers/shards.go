package workers

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/jackc/pgx/v5"

	"backend/internal/db/sqlc"
	"backend/internal/shardtx"
)

// noAccountShard is the country_shard of the rows that belong to no account.
const noAccountShard int32 = 0

// drainShards is the maxBatches of a job that runs until no number has more
// due rows. Such a job's batches remove or change the rows that they select,
// so it ends.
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

// eachCountryShard calls batch for the numbers in turns (CS-WRT-005), from a
// random one so that none is always last. batch reports whether its number has
// more due rows. A run makes at most maxBatches calls, but at least one for
// each number. A number that fails is left for a later run and the others
// continue.
func eachCountryShard(
	ctx context.Context, numbers []int32, maxBatches int,
	batch func(number int32) (bool, error),
) error {
	queue := make([]int32, 0, len(numbers))
	if len(numbers) > 0 {
		start := rand.IntN(len(numbers))
		queue = append(append(queue, numbers[start:]...), numbers[:start]...)
	}
	var failures []error
	for range max(maxBatches, len(numbers)) {
		if len(queue) == 0 || ctx.Err() != nil {
			break
		}
		number := queue[0]
		queue = queue[1:]
		more, err := batch(number)
		if err != nil {
			failures = append(failures,
				fmt.Errorf("country shard %d: %w", number, err))
			continue
		}
		if more {
			queue = append(queue, number)
		}
	}
	return errors.Join(failures...)
}
