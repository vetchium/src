// Package metrics exposes process metrics in the Prometheus text format: Go
// runtime and process figures, HTTP request durations by route, and
// PostgreSQL query durations by sqlc query name, and outbox event delivery
// attempts by result. Every label value comes from a closed set (registered
// route patterns, status codes, query names, delivery results), so no
// request path, identifier, or personal data reaches a label.
package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// registry holds every metric this process exports. It is process-wide
// because each backend executable runs one HTTP stack and one pool.
var registry = newRegistry()

func newRegistry() *prometheus.Registry {
	r := prometheus.NewRegistry()
	r.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		httpDuration,
		queryDuration,
		poolStats,
		federationEvents,
		federationBatchSize,
		jobDuration,
		jobInterval,
	)
	return r
}

// Handler serves the process metrics for a scraper.
func Handler() http.Handler {
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{})
}

// Register adds a process-specific collector to the metrics every scraper
// reads. It panics on a duplicate registration, like prometheus.MustRegister.
func Register(collector prometheus.Collector) {
	registry.MustRegister(collector)
}
