package metrics

import "github.com/prometheus/client_golang/prometheus"

// Outcomes of one delivery attempt of an outbox event, the closed label set of
// federation_events_total.
const (
	FederationDelivered = "delivered"
	FederationFailed    = "failed"
	FederationRetried   = "retried"
)

var federationEvents = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "federation_events_total",
		Help: "Outbox event delivery attempts, by result: delivered, failed " +
			"(refused for good), or retried.",
	},
	[]string{"result"},
)

var federationBatchSize = prometheus.NewHistogram(
	prometheus.HistogramOpts{
		Name:    "federation_delivery_batch_size",
		Help:    "Outbox events claimed by one delivery batch.",
		Buckets: []float64{1, 5, 10, 25, 50, 75, 100},
	},
)

// CountFederationEvents adds count delivery attempts with result, one of the
// Federation constants.
func CountFederationEvents(result string, count int) {
	federationEvents.WithLabelValues(result).Add(float64(count))
}

// ObserveFederationBatch records the size of a claimed delivery batch.
func ObserveFederationBatch(size int) {
	federationBatchSize.Observe(float64(size))
}
