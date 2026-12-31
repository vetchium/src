package unconverted

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

func Begins(ctx context.Context, pool *pgxpool.Pool) error { // want Begins:"commits 1"
	_, err := pool.Begin(ctx)
	return err
}
