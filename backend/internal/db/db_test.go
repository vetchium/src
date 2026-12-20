package db

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/internal/metrics"
)

func TestConnectKeepsPoolWhenDatabaseIsUnavailable(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	pool, err := Connect(
		context.Background(),
		"postgresql://user:password@127.0.0.1:1/database"+
			"?sslmode=disable&connect_timeout=1",
		4,
		logger,
	)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer pool.Close()

	if !bytes.Contains(logs.Bytes(), []byte("database unavailable")) {
		t.Fatalf("log = %q, want database unavailable warning", logs.String())
	}
}

func TestConnectSetsBoundedConnectionTimeout(t *testing.T) {
	pool, err := Connect(
		context.Background(),
		"postgresql://user:password@127.0.0.1:1/database"+
			"?sslmode=disable",
		4,
		slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer pool.Close()

	connectTimeout := pool.Config().ConnConfig.ConnectTimeout
	if connectTimeout != databaseConnectTimeout {
		t.Fatalf(
			"ConnectTimeout = %s, want %s",
			connectTimeout, databaseConnectTimeout,
		)
	}
	if got := pool.Config().PingTimeout; got != databaseConnectTimeout {
		t.Fatalf("PingTimeout = %s, want %s", got, databaseConnectTimeout)
	}
}

func TestConnectSizesThePool(t *testing.T) {
	pool, err := Connect(
		context.Background(),
		"postgresql://user:password@127.0.0.1:1/database"+
			"?sslmode=disable&connect_timeout=1&pool_max_conns=3",
		20,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer pool.Close()
	if got := pool.Config().MaxConns; got != 20 {
		t.Fatalf("MaxConns = %d, want the configured 20", got)
	}
}

func TestConnectRejectsNonPositivePoolSize(t *testing.T) {
	for _, size := range []int32{0, -1} {
		pool, err := Connect(
			context.Background(),
			"postgresql://user:password@127.0.0.1:1/database?sslmode=disable",
			size,
			slog.New(slog.NewTextHandler(io.Discard, nil)),
		)
		if err == nil {
			pool.Close()
			t.Fatalf("Connect(%d) error = nil, want pool size error", size)
		}
	}
}

func TestConnectRejectsInvalidConfiguration(t *testing.T) {
	pool, err := Connect(
		context.Background(),
		"postgresql://%zz",
		4,
		slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	)
	if err == nil {
		pool.Close()
		t.Fatal("Connect() error = nil, want configuration error")
	}
}

func TestConnectInstrumentsThePool(t *testing.T) {
	pool, err := Connect(
		context.Background(),
		"postgresql://user:password@127.0.0.1:1/database"+
			"?sslmode=disable&connect_timeout=1",
		4,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer pool.Close()
	if _, ok := pool.Config().ConnConfig.Tracer.(metrics.QueryTracer); !ok {
		t.Fatalf("tracer = %T, want metrics.QueryTracer",
			pool.Config().ConnConfig.Tracer)
	}
	recorder := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(
		recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil),
	)
	if !strings.Contains(recorder.Body.String(), "db_client_connections_max") {
		t.Fatal("pool statistics are missing from the metrics")
	}
}
