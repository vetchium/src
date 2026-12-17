package service

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer collects log output that the server goroutine writes while the
// test goroutine reads it.
type syncBuffer struct {
	mutex   sync.Mutex
	written bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.written.Write(p)
}

func (b *syncBuffer) String() string {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return b.written.String()
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return address
}

func TestListenAndServeShutsDownWhenTheContextIsCancelled(t *testing.T) {
	logged := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logged, nil))
	address := freeAddress(t)
	ctx, cancel := context.WithCancel(t.Context())

	served := make(chan error, 1)
	go func() {
		served <- ListenAndServe(ctx, log, address, http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			},
		))
	}()

	client := http.Client{Timeout: 2 * time.Second}
	var response *http.Response
	var err error
	// The listener opens asynchronously, so retry until it answers.
	for range 50 {
		response, err = client.Get("http://" + address + "/")
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("server never accepted a request: %v", err)
	}
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d", response.StatusCode)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("ListenAndServe() = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenAndServe did not return after cancellation")
	}
	if !strings.Contains(logged.String(), "shutdown") {
		t.Fatalf("log = %s", logged.String())
	}
}

func TestListenAndServeReportsAnUnusableAddress(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	err := ListenAndServe(
		t.Context(), log, "127.0.0.1:not-a-port", http.NewServeMux(),
	)
	if err == nil {
		t.Fatal("ListenAndServe() accepted an unusable address")
	}
}

func TestListenAndServeTLSRequiresConfiguration(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	err := ListenAndServeTLS(
		t.Context(), log, "127.0.0.1:0", http.NewServeMux(), nil,
	)
	if err == nil {
		t.Fatal("ListenAndServeTLS() accepted a nil TLS configuration")
	}
}

func TestListenAndServeEndpointsServesAndDrainsEveryListener(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	firstAddress := freeAddress(t)
	secondAddress := freeAddress(t)
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	go func() {
		served <- ListenAndServeEndpoints(ctx, log,
			Endpoint{Name: "first", Address: firstAddress, Handler: handler},
			Endpoint{Name: "second", Address: secondAddress, Handler: handler},
		)
	}()

	client := http.Client{Timeout: 2 * time.Second}
	for _, address := range []string{firstAddress, secondAddress} {
		var response *http.Response
		var err error
		for range 50 {
			response, err = client.Get("http://" + address + "/")
			if err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("listener %s never accepted a request: %v", address, err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			t.Fatalf("listener %s status = %d", address, response.StatusCode)
		}
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("ListenAndServeEndpoints() = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenAndServeEndpoints did not return after cancellation")
	}
}

func TestListenAndServeEndpointsValidatesBeforeStarting(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	address := freeAddress(t)
	err := ListenAndServeEndpoints(t.Context(), log,
		Endpoint{Name: "valid", Address: address, Handler: http.NewServeMux()},
		Endpoint{Name: "", Address: freeAddress(t), Handler: http.NewServeMux()},
	)
	if err == nil {
		t.Fatal("ListenAndServeEndpoints() accepted an unnamed endpoint")
	}
	listener, listenErr := net.Listen("tcp", address)
	if listenErr != nil {
		t.Fatalf("first endpoint started before validation completed: %v", listenErr)
	}
	_ = listener.Close()
}

func TestWithTenantBindsTheTenantToEveryRecord(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	var logged bytes.Buffer
	log := WithTenant(slog.New(slog.NewTextHandler(&logged, nil)), "sgp")
	log.Info("started")
	slog.Info("started through the default logger")
	if strings.Count(logged.String(), "tenant=sgp") != 2 {
		t.Fatalf("log = %s", logged.String())
	}
}

// getWithRetry waits for a listener the server goroutine is still starting.
func getWithRetry(t *testing.T, url string) (int, string) {
	t.Helper()
	client := http.Client{Timeout: 2 * time.Second}
	var err error
	for range 50 {
		var response *http.Response
		response, err = client.Get(url)
		if err == nil {
			body, readErr := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if readErr != nil {
				t.Fatal(readErr)
			}
			return response.StatusCode, string(body)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never answered: %v", url, err)
	return 0, ""
}

// setMetricsAddress points the metrics listener at a free port for one test.
// Callers do not run in parallel: metricsAddress is process-wide.
func setMetricsAddress(t *testing.T) string {
	t.Helper()
	address := freeAddress(t)
	previous := metricsAddress
	metricsAddress = address
	t.Cleanup(func() { metricsAddress = previous })
	return address
}

func TestListenAndServeEndpointsAddsTheMetricsListener(t *testing.T) {
	metricsListener := setMetricsAddress(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() {
		served <- ListenAndServe(ctx, log, freeAddress(t), http.NewServeMux())
	}()

	status, body := getWithRetry(t, "http://"+metricsListener+"/metrics")
	if status != http.StatusOK || !strings.Contains(body, "go_goroutines") {
		t.Fatalf("metrics status = %d, body = %.200q", status, body)
	}
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("ListenAndServe() = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenAndServe did not return after cancellation")
	}
}

func TestServeMetricsServesUntilTheContextIsCancelled(t *testing.T) {
	metricsListener := setMetricsAddress(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- ServeMetrics(ctx, log) }()

	status, body := getWithRetry(t, "http://"+metricsListener+"/metrics")
	if status != http.StatusOK || !strings.Contains(body, "go_goroutines") {
		t.Fatalf("metrics status = %d, body = %.200q", status, body)
	}
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("ServeMetrics() = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ServeMetrics did not return after cancellation")
	}
}

// takeMetricsAddress points the metrics listener at a port another listener
// already holds.
func takeMetricsAddress(t *testing.T) {
	t.Helper()
	holder, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close() })
	previous := metricsAddress
	metricsAddress = holder.Addr().String()
	t.Cleanup(func() { metricsAddress = previous })
}

func TestServeMetricsReportsAnUnusableAddress(t *testing.T) {
	takeMetricsAddress(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := ServeMetrics(t.Context(), log); err == nil {
		t.Fatal("ServeMetrics() accepted an address in use")
	}
}

func TestListenAndServeStopsWhenTheMetricsListenerFails(t *testing.T) {
	takeMetricsAddress(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	served := make(chan error, 1)
	go func() {
		served <- ListenAndServe(
			t.Context(), log, freeAddress(t), http.NewServeMux(),
		)
	}()
	select {
	case err := <-served:
		if err == nil {
			t.Fatal("ListenAndServe() = nil after the metrics listener failed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenAndServe kept serving after the metrics listener failed")
	}
}

func TestServeMetricsWithoutAnAddressWaitsForShutdown(t *testing.T) {
	previous := metricsAddress
	metricsAddress = ""
	t.Cleanup(func() { metricsAddress = previous })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := ServeMetrics(ctx, log); err != nil {
		t.Fatalf("ServeMetrics() = %v", err)
	}
}
