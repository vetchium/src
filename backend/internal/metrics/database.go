package metrics

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prometheus/client_golang/prometheus"
)

// otherQuery labels SQL that carries no sqlc name, such as a connection probe.
const otherQuery = "other"

// queryOutcome is the outcome label of a statement.
type queryOutcome string

const (
	queryOK     queryOutcome = "ok"
	queryFailed queryOutcome = "error"
)

// connectionState is the state label of a pool connection.
type connectionState string

const (
	connectionAcquired     connectionState = "acquired"
	connectionIdle         connectionState = "idle"
	connectionConstructing connectionState = "constructing"
)

var queryDuration = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name: "db_client_query_duration_seconds",
		Help: "Time from sending a statement to finishing its result, by " +
			"sqlc query name and outcome.",
		Buckets: []float64{
			0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5,
			1, 2.5,
		},
	},
	[]string{"query", "outcome"},
)

// QueryTracer records every statement a pgx connection runs.
type QueryTracer struct{}

type queryStartKey struct{}

type queryStart struct {
	name    string
	started time.Time
}

func (QueryTracer) TraceQueryStart(
	ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData,
) context.Context {
	return context.WithValue(ctx, queryStartKey{}, queryStart{
		name: QueryName(data.SQL), started: time.Now(),
	})
}

func (QueryTracer) TraceQueryEnd(
	ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData,
) {
	start, ok := ctx.Value(queryStartKey{}).(queryStart)
	if !ok {
		return
	}
	outcome := queryOK
	if data.Err != nil {
		outcome = queryFailed
	}
	queryDuration.WithLabelValues(start.name, string(outcome)).
		Observe(time.Since(start.started).Seconds())
}

// QueryName reports the label for sql: the name sqlc writes as the first line
// of every generated statement ("-- name: GetUser :one"), the transaction
// keyword pgx sends for begin, commit, and rollback, or otherQuery.
func QueryName(sql string) string {
	if rest, ok := strings.CutPrefix(sql, "-- name: "); ok {
		line, _, _ := strings.Cut(rest, "\n")
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.HasPrefix(fields[1], ":") {
			return fields[0]
		}
		return otherQuery
	}
	keyword, _, _ := strings.Cut(strings.TrimSpace(sql), " ")
	switch keyword = strings.ToLower(keyword); keyword {
	case "begin", "commit", "rollback":
		return keyword
	}
	return otherQuery
}

// ObservePool exports pool's connection and acquire statistics. Each process
// opens one pool, so a later call replaces the earlier pool.
func ObservePool(pool *pgxpool.Pool) {
	poolStats.pool.Store(pool)
}

var poolStats = &poolCollector{}

var (
	connectionsDesc = prometheus.NewDesc(
		"db_client_connections",
		"Connections in the pool, by state.",
		[]string{"state"}, nil,
	)
	maxConnectionsDesc = prometheus.NewDesc(
		"db_client_connections_max",
		"Most connections the pool may open.",
		nil, nil,
	)
	acquiresDesc = prometheus.NewDesc(
		"db_client_connection_acquires_total",
		"Connections acquired from the pool.",
		nil, nil,
	)
	emptyAcquiresDesc = prometheus.NewDesc(
		"db_client_connection_empty_acquires_total",
		"Acquires that waited because no idle connection was available.",
		nil, nil,
	)
	acquireWaitDesc = prometheus.NewDesc(
		"db_client_connection_acquire_wait_seconds_total",
		"Total time spent waiting to acquire a connection.",
		nil, nil,
	)
)

type poolCollector struct {
	pool atomic.Pointer[pgxpool.Pool]
}

func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- connectionsDesc
	ch <- maxConnectionsDesc
	ch <- acquiresDesc
	ch <- emptyAcquiresDesc
	ch <- acquireWaitDesc
}

func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	pool := c.pool.Load()
	if pool == nil {
		return
	}
	stat := pool.Stat()
	gauge, counter := prometheus.GaugeValue, prometheus.CounterValue
	ch <- prometheus.MustNewConstMetric(
		connectionsDesc, gauge, float64(stat.AcquiredConns()),
		string(connectionAcquired),
	)
	ch <- prometheus.MustNewConstMetric(
		connectionsDesc, gauge, float64(stat.IdleConns()),
		string(connectionIdle),
	)
	ch <- prometheus.MustNewConstMetric(
		connectionsDesc, gauge, float64(stat.ConstructingConns()),
		string(connectionConstructing),
	)
	ch <- prometheus.MustNewConstMetric(
		maxConnectionsDesc, gauge, float64(stat.MaxConns()),
	)
	ch <- prometheus.MustNewConstMetric(
		acquiresDesc, counter, float64(stat.AcquireCount()),
	)
	ch <- prometheus.MustNewConstMetric(
		emptyAcquiresDesc, counter, float64(stat.EmptyAcquireCount()),
	)
	ch <- prometheus.MustNewConstMetric(
		acquireWaitDesc, counter, stat.AcquireDuration().Seconds(),
	)
}
