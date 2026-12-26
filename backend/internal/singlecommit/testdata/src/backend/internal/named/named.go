package named

import (
	"context"

	"backend/internal/db/sqlc"
	"backend/internal/shardtx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Server struct {
	Pool    *pgxpool.Pool
	Queries *sqlc.Queries
}

func Converted(ctx context.Context, s *Server) error { // want Converted:"commits 1"
	tx, err := shardtx.Begin(ctx, s.Pool, 1)
	if err != nil {
		return err
	}
	if err := write(ctx, sqlc.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func write(ctx context.Context, q *sqlc.Queries) error { // want write:"commits 0 param1=1"
	return q.SaveUser(ctx)
}

func Read(ctx context.Context, s *Server) error {
	return s.Queries.ReadUser(ctx)
}

func Begins(ctx context.Context, s *Server) error { // want Begins:"commits 1"
	_, err := s.Pool.Begin(ctx) // want `Begin begins a transaction`
	return err
}

func BeginsWithOptions(ctx context.Context, s *Server) error { // want BeginsWithOptions:"commits 1"
	_, err := s.Pool.BeginTx(ctx, pgx.TxOptions{}) // want `BeginTx begins a transaction`
	return err
}

func PoolWrite(ctx context.Context, s *Server) error { // want PoolWrite:"commits 1"
	return s.Queries.SaveUser(ctx) // want `SaveUser writes through pool-bound Queries`
}

func PoolThroughHelper(ctx context.Context, s *Server) error { // want PoolThroughHelper:"commits 1"
	return write(ctx, s.Queries) // want `write writes through pool-bound Queries`
}

func PassedOn(ctx context.Context, s *Server) func(context.Context) error {
	return s.Queries.SaveUser // want `SaveUser is passed on`
}

//vetchium:global-database
func Global(ctx context.Context, s *Server) error { // want Global:"commits 1"
	_, err := s.Pool.Begin(ctx)
	return err
}
