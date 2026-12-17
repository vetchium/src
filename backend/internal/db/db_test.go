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

func TestConnectRejectsInvalidConfiguration(t *testing.T) {
	pool, err := Connect(
		context.Background(),
		"postgresql://%zz",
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
