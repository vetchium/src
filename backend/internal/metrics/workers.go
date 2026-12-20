package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// jobResult is the result label of one job run.
type jobResult string

const (
	jobSucceeded jobResult = "success"
	jobFailed    jobResult = "error"
)

var jobDuration = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name: "workers_job_duration_seconds",
		Help: "Time one run of a periodic worker job took, by worker job and result.",
		// Jobs range from a single-row claim to a batch sweep that runs up
		// to an hour, so a p95 near a long interval stays measurable.
		Buckets: []float64{
			0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60,
			120, 300, 600, 1800, 3600,
		},
	},
	[]string{"worker_job", "result"},
)

var jobInterval = prometheus.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "workers_job_interval_seconds",
		Help: "Configured wait between two runs of a periodic worker job.",
	},
	[]string{"worker_job"},
)

// SetJobInterval records the wait a job takes between runs. A job whose run
// time approaches it never idles.
func SetJobInterval(job string, interval time.Duration) {
	jobInterval.WithLabelValues(job).Set(interval.Seconds())
}

// ObserveJobRun records how long one run of a job took.
func ObserveJobRun(job string, took time.Duration, err error) {
	result := jobSucceeded
	if err != nil {
		result = jobFailed
	}
	jobDuration.WithLabelValues(job, string(result)).Observe(took.Seconds())
}
