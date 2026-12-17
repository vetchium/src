package metrics

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
)

// sampleCount reads how many observations one labelled histogram holds.
func sampleCount(
	t *testing.T, vec *prometheus.HistogramVec, labels ...string,
) uint64 {
	t.Helper()
	var metric dto.Metric
	observer := vec.WithLabelValues(labels...)
	if err := observer.(prometheus.Metric).Write(&metric); err != nil {
		t.Fatal(err)
	}
	return metric.GetHistogram().GetSampleCount()
}

func TestInstrumentLabelsTheMatchedPatternAndStatus(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /instrument-test/items/{id}",
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusConflict)
		})
	handler := Instrument(mux, mux)
	route := "POST /instrument-test/items/{id}"
	before := sampleCount(t, httpDuration, route, "409")

	for _, id := range []string{"a", "b"} {
		request := httptest.NewRequest(
			http.MethodPost, "/instrument-test/items/"+id, nil,
		)
		handler.ServeHTTP(httptest.NewRecorder(), request)
	}
	if got := sampleCount(t, httpDuration, route, "409") - before; got != 2 {
		t.Fatalf("new samples = %d, want 2 for both item IDs in one series", got)
	}
}

func TestInstrumentGroupsUnmatchedPaths(t *testing.T) {
	mux := http.NewServeMux()
	handler := Instrument(mux, mux)
	before := sampleCount(t, httpDuration, unmatchedRoute, "404")
	for _, path := range []string{"/instrument-test/x", "/instrument-test/y"} {
		handler.ServeHTTP(
			httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil),
		)
	}
	if got := sampleCount(t, httpDuration, unmatchedRoute, "404"); got != before+2 {
		t.Fatalf("unmatched samples = %d, want %d", got, before+2)
	}
}

func TestInstrumentNeverLabelsARedirectWithTheClientPath(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /instrument-test/dir/", func(http.ResponseWriter, *http.Request) {})
	request := httptest.NewRequest(http.MethodGet, "/instrument-test/dir", nil)
	// ServeMux picks the redirect status itself, so read it from ServeMux.
	expected := httptest.NewRecorder()
	mux.ServeHTTP(expected, request)
	if expected.Code < 300 || expected.Code > 399 {
		t.Fatalf("ServeMux status = %d, want a redirect", expected.Code)
	}
	code := strconv.Itoa(expected.Code)
	before := sampleCount(t, httpDuration, redirectRoute, code)
	Instrument(mux, mux).ServeHTTP(httptest.NewRecorder(), request)
	if got := sampleCount(t, httpDuration, redirectRoute, code) - before; got != 1 {
		t.Fatalf("new redirect samples = %d, want 1", got)
	}
}

func TestInstrumentRecordsAnImplicitOK(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /instrument-test/empty", func(http.ResponseWriter, *http.Request) {})
	before := sampleCount(t, httpDuration, "GET /instrument-test/empty", "200")
	Instrument(mux, mux).ServeHTTP(
		httptest.NewRecorder(),
		httptest.NewRequest(http.MethodGet, "/instrument-test/empty", nil),
	)
	if got := sampleCount(t, httpDuration, "GET /instrument-test/empty", "200") - before; got != 1 {
		t.Fatalf("new samples = %d, want 1", got)
	}
}

func TestInstrumentRecordsAPanicAsAnInternalError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /instrument-test/abort", func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})
	before := sampleCount(t, httpDuration, "GET /instrument-test/abort", "500")
	func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Fatalf("recovered = %v, want the handler's panic", recovered)
			}
		}()
		Instrument(mux, mux).ServeHTTP(
			httptest.NewRecorder(),
			httptest.NewRequest(http.MethodGet, "/instrument-test/abort", nil),
		)
	}()
	if got := sampleCount(t, httpDuration, "GET /instrument-test/abort", "500") - before; got != 1 {
		t.Fatalf("new samples = %d, want 1", got)
	}
}

func TestInstrumentRecordsTheStatusWrittenBeforeAPanic(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /instrument-test/late-abort",
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
			panic(http.ErrAbortHandler)
		})
	route := "GET /instrument-test/late-abort"
	before := sampleCount(t, httpDuration, route, "202")
	func() {
		defer func() { _ = recover() }()
		Instrument(mux, mux).ServeHTTP(
			httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/instrument-test/late-abort", nil),
		)
	}()
	if got := sampleCount(t, httpDuration, route, "202") - before; got != 1 {
		t.Fatalf("new samples = %d, want 1 with the status the client received", got)
	}
}

// The MCP server streams responses, so the wrapped writer must still flush.
func TestInstrumentKeepsTheResponseWriterFlushable(t *testing.T) {
	mux := http.NewServeMux()
	var flushErr error
	flushable := false
	mux.HandleFunc("GET /instrument-test/stream",
		func(w http.ResponseWriter, _ *http.Request) {
			_, flushable = w.(http.Flusher)
			flushErr = http.NewResponseController(w).Flush()
		})
	recorder := httptest.NewRecorder()
	Instrument(mux, mux).ServeHTTP(
		recorder, httptest.NewRequest(http.MethodGet, "/instrument-test/stream", nil),
	)
	if !flushable || flushErr != nil || !recorder.Flushed {
		t.Fatalf("flushable = %t, Flush() = %v, flushed = %t",
			flushable, flushErr, recorder.Flushed)
	}
}

func TestQueryName(t *testing.T) {
	for sql, want := range map[string]string{
		"-- name: GetHubUser :one\nSELECT 1": "GetHubUser",
		"-- name: ListPosts :many\nSELECT 1": "ListPosts",
		"-- name: \nSELECT 1":                otherQuery,
		"-- name: NoKind":                    otherQuery,
		"begin isolation level serializable": "begin",
		"commit":                             "commit",
		" ROLLBACK":                          "rollback",
		"SELECT 1":                           otherQuery,
		"":                                   otherQuery,
	} {
		if got := QueryName(sql); got != want {
			t.Errorf("QueryName(%q) = %q, want %q", sql, got, want)
		}
	}
}

func TestQueryTracerRecordsDurationAndOutcome(t *testing.T) {
	var tracer QueryTracer
	sql := "-- name: QueryTracerTest :exec\nDELETE FROM nothing"
	before := map[string]uint64{}
	for _, outcome := range []string{"ok", "error"} {
		before[outcome] = sampleCount(t, queryDuration, "QueryTracerTest", outcome)
	}
	for _, err := range []error{nil, errors.New("failed")} {
		ctx := tracer.TraceQueryStart(
			context.Background(), nil, pgx.TraceQueryStartData{SQL: sql},
		)
		tracer.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{Err: err})
	}
	for _, outcome := range []string{"ok", "error"} {
		got := sampleCount(t, queryDuration, "QueryTracerTest", outcome) - before[outcome]
		if got != 1 {
			t.Errorf("%s new samples = %d, want 1", outcome, got)
		}
	}
}

func TestQueryTracerIgnoresAnEndWithoutAStart(t *testing.T) {
	before := testutil.CollectAndCount(queryDuration)
	QueryTracer{}.TraceQueryEnd(context.Background(), nil, pgx.TraceQueryEndData{})
	if got := testutil.CollectAndCount(queryDuration); got != before {
		t.Fatalf("series = %d, want %d", got, before)
	}
}

func TestObservePoolExportsPoolStatistics(t *testing.T) {
	pool, err := pgxpool.New(
		context.Background(),
		"postgresql://user:password@127.0.0.1:1/database?sslmode=disable",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ObservePool(pool)
	// Three connection states plus four single-value statistics.
	if got := testutil.CollectAndCount(poolStats); got != 7 {
		t.Fatalf("pool metrics = %d, want 7", got)
	}
}

func TestHandlerServesTheRegistry(t *testing.T) {
	recorder := httptest.NewRecorder()
	Handler().ServeHTTP(
		recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil),
	)
	body, err := io.ReadAll(recorder.Result().Body)
	if err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || !strings.Contains(string(body), "go_goroutines") {
		t.Fatalf("status = %d, body = %.200q", recorder.Code, body)
	}
}
