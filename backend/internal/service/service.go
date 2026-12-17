// Package service provides the process lifecycle every backend executable
// shares: the healthcheck subcommand, the JSON process logger, signal
// handling, and graceful HTTP shutdown. Each cmd/ package supplies only what
// differs, which is its dependency wiring and its routes.
package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"backend/internal/apiserver"
	"backend/internal/metrics"
)

// readHeaderTimeout bounds how long a client may take to send its request
// headers, which is what a slow-header attack stretches out.
const readHeaderTimeout = 5 * time.Second

// shutdownTimeout bounds how long a graceful shutdown waits for in-flight
// requests before the process exits anyway.
const shutdownTimeout = 15 * time.Second

// metricsAddress is where this process serves its metrics, or "" for none.
// Main sets it once before run starts; tests set it directly.
var metricsAddress string

// Main is the body of an HTTP service's main(). It resolves the listen
// address, answers the "healthcheck" subcommand the container image's
// HEALTHCHECK invokes, installs the process logger, and reports a failed run.
func Main(component string, run func(*slog.Logger, string) error) {
	MainWithHealthCheck(component, run, apiserver.SelfCheck)
}

func MainWithHealthCheck(
	component string, run func(*slog.Logger, string) error,
	healthCheck func(string) error,
) {
	address, err := apiserver.ListenAddress()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	resolveMetricsAddress()
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := healthCheck(address); err != nil {
			os.Exit(1)
		}
		return
	}
	log := Logger(component)
	if err := run(log, address); err != nil {
		exit(log, err)
	}
}

// MainWithoutServer is Main for a process that serves no API and therefore
// has no listen address or healthcheck subcommand. Its run serves metrics
// through ServeMetrics.
func MainWithoutServer(component string, run func(*slog.Logger) error) {
	resolveMetricsAddress()
	log := Logger(component)
	if err := run(log); err != nil {
		exit(log, err)
	}
}

func resolveMetricsAddress() {
	address, err := apiserver.MetricsListenAddress()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	metricsAddress = address
}

func metricsEndpoint() Endpoint {
	return Endpoint{
		Name: "metrics", Address: metricsAddress, Handler: metrics.Handler(),
	}
}

// ServeMetrics serves this process's metrics, if it has a metrics address,
// until ctx is cancelled or the metrics listener fails. A process without an
// API calls it once its work has started in the background.
func ServeMetrics(ctx context.Context, log *slog.Logger) error {
	if metricsAddress == "" {
		<-ctx.Done()
		log.Info("shutdown requested", "event", "shutdown", "error", ctx.Err())
		return nil
	}
	return serveEndpoints(ctx, log, metricsEndpoint())
}

// Logger builds the process logger and installs it as the slog default.
func Logger(component string) *slog.Logger {
	handler := slog.NewJSONHandler(
		os.Stdout, &slog.HandlerOptions{AddSource: true},
	)
	log := slog.New(handler).With("component", component)
	slog.SetDefault(log)
	return log
}

// WithTenant binds the tenant to every subsequent log record, including those
// written through the slog default.
func WithTenant(log *slog.Logger, tenantID string) *slog.Logger {
	log = log.With("tenant", tenantID)
	slog.SetDefault(log)
	return log
}

// SignalContext is cancelled when the container runtime asks the process to
// stop.
func SignalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(
		context.Background(), os.Interrupt, syscall.SIGTERM,
	)
}

// ListenAndServe serves handler until it fails or ctx is cancelled, then
// drains in-flight requests.
func ListenAndServe(
	ctx context.Context, log *slog.Logger,
	address string, handler http.Handler,
) error {
	return ListenAndServeEndpoints(ctx, log, Endpoint{
		Name: "http", Address: address, Handler: handler,
	})
}

// ListenAndServeTLS is ListenAndServe for an HTTPS service. The caller owns
// certificate loading so startup fails before the listener becomes visible.
func ListenAndServeTLS(
	ctx context.Context, log *slog.Logger, address string,
	handler http.Handler, tlsConfig *tls.Config,
) error {
	if tlsConfig == nil {
		return fmt.Errorf("TLS server configuration is required")
	}
	return ListenAndServeEndpoints(ctx, log, Endpoint{
		Name: "https", Address: address, Handler: handler, TLSConfig: tlsConfig,
	})
}

type Endpoint struct {
	Name      string
	Address   string
	Handler   http.Handler
	TLSConfig *tls.Config
}

// ListenAndServeEndpoints runs one process-local listener set, plus the
// metrics listener Main configured, and drains every listener if one fails or
// shutdown is requested. Mesh API uses this to keep its tenant-local relay
// separate from its private-CA peer boundary.
func ListenAndServeEndpoints(
	ctx context.Context, log *slog.Logger, endpoints ...Endpoint,
) error {
	if len(endpoints) == 0 {
		return fmt.Errorf("at least one HTTP endpoint is required")
	}
	for _, endpoint := range endpoints {
		if endpoint.Name == "" || endpoint.Address == "" || endpoint.Handler == nil {
			return fmt.Errorf("HTTP endpoint name, address, and handler are required")
		}
	}
	if metricsAddress != "" {
		endpoints = append(slices.Clip(endpoints), metricsEndpoint())
	}
	return serveEndpoints(ctx, log, endpoints...)
}

func serveEndpoints(
	ctx context.Context, log *slog.Logger, endpoints ...Endpoint,
) error {
	servers := make([]*http.Server, 0, len(endpoints))
	for _, endpoint := range endpoints {
		server := &http.Server{
			Addr: endpoint.Address, Handler: endpoint.Handler,
			ReadHeaderTimeout: readHeaderTimeout, TLSConfig: endpoint.TLSConfig,
		}
		servers = append(servers, server)
	}
	failed := make(chan error, len(endpoints))
	for i, endpoint := range endpoints {
		go serveEndpoint(log, endpoint.Name, servers[i], failed)
	}

	var serveErr error
	select {
	case serveErr = <-failed:
	case <-ctx.Done():
		log.Info("shutdown requested", "event", "shutdown", "error", ctx.Err())
	}

	// A fresh context: the one that triggered the shutdown is already done.
	shutdownCtx, cancel := context.WithTimeout(
		context.Background(), shutdownTimeout,
	)
	defer cancel()
	for _, server := range servers {
		if err := server.Shutdown(shutdownCtx); err != nil && serveErr == nil {
			serveErr = err
		}
	}
	return serveErr
}

func serveEndpoint(
	log *slog.Logger, name string, server *http.Server, failed chan<- error,
) {
	log.Info("server started", "endpoint", name, "address", server.Addr)
	var err error
	if server.TLSConfig == nil {
		err = server.ListenAndServe()
	} else {
		err = server.ListenAndServeTLS("", "")
	}
	if errors.Is(err, http.ErrServerClosed) {
		log.Info(
			"HTTP server closed", "event", "server_closed", "endpoint", name,
			"error", err,
		)
		err = nil
	}
	failed <- err
}

func exit(log *slog.Logger, err error) {
	log.Error(
		"process exited with error", "event", "process_exit", "error", err,
	)
	os.Exit(1)
}
