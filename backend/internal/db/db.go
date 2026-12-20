package db

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/metrics"
)

const databaseConnectTimeout = 10 * time.Second

func Connect(
	ctx context.Context, databaseURL string, maxConnections int32,
	log *slog.Logger,
) (*pgxpool.Pool, error) {
	if maxConnections < 1 {
		return nil, fmt.Errorf("database pool size must be positive")
	}
	poolConfig, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database configuration: %w", err)
	}
	// The configuration, not the URL or the CPU count pgx defaults to, sizes
	// the pool.
	poolConfig.MaxConns = maxConnections
	if poolConfig.ConnConfig.ConnectTimeout == 0 {
		poolConfig.ConnConfig.ConnectTimeout = databaseConnectTimeout
	}
	if poolConfig.PingTimeout == 0 {
		poolConfig.PingTimeout = databaseConnectTimeout
	}
	poolConfig.ConnConfig.RuntimeParams["timezone"] = "UTC"
	poolConfig.ConnConfig.Tracer = metrics.QueryTracer{}

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	metrics.ObservePool(pool)

	connectCtx, cancel := context.WithTimeout(ctx, databaseConnectTimeout)
	defer cancel()
	if err := pool.Ping(connectCtx); err != nil {
		// Keep the pool open: pgx connects lazily and replaces unhealthy
		// connections. Later operations can therefore recover without a
		// restart when PostgreSQL becomes available again.
		message := "database unavailable; operations will retry " +
			"through the connection pool"
		log.Warn(message, "event", "database_unavailable", "error", err)
		return pool, nil
	}
	log.Info("database connected")
	return pool, nil
}
