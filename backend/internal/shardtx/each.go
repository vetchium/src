package shardtx

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
)

// EachShard calls batch for the numbers in turns (CS-WRT-005), from a random
// one so that none is always last. batch reports whether its number has more
// due rows. A run makes at most maxBatches calls, but at least one for each
// number. A number that fails is left for a later run and the others continue.
func EachShard(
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
