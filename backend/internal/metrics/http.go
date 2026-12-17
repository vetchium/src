package metrics

import (
	"net/http"
	"reflect"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/prometheus/client_golang/prometheus"
)

// unmatchedRoute labels a request no registered pattern serves, so probes of
// arbitrary paths share one series.
const unmatchedRoute = "unmatched"

// redirectRoute labels a request ServeMux answers with its own redirect to a
// canonical path. For its trailing-slash redirect, ServeMux reports the
// client's path as the pattern, so every ServeMux redirect gets this label.
const redirectRoute = "redirect"

var muxRedirect = reflect.TypeOf(http.RedirectHandler("/", http.StatusMovedPermanently))

var httpDuration = prometheus.NewHistogramVec(
	prometheus.HistogramOpts{
		Name: "http_server_request_duration_seconds",
		Help: "Time to serve an HTTP request, by route pattern and status code.",
		Buckets: []float64{
			0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10,
		},
	},
	[]string{"route", "code"},
)

// Instrument records the duration and status code of every request next
// serves. It wraps the outermost handler so authentication rejections and
// recovered panics are counted too; the route label is the pattern mux would
// match, looked up before serving because inner middleware may replace the
// request that mux annotates.
func Instrument(mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := unmatchedRoute
		switch handler, pattern := mux.Handler(r); {
		case reflect.TypeOf(handler) == muxRedirect:
			route = redirectRoute
		case pattern != "":
			route = pattern
		}
		started := time.Now()
		wrapped := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		completed := false
		defer func() {
			code := wrapped.Status()
			if code == 0 {
				// A panic before any write reaches the server, which drops
				// the connection: record it as 500. A handler that returns
				// without writing gets net/http's implicit 200.
				code = http.StatusOK
				if !completed {
					code = http.StatusInternalServerError
				}
			}
			httpDuration.WithLabelValues(route, strconv.Itoa(code)).
				Observe(time.Since(started).Seconds())
		}()
		next.ServeHTTP(wrapped, r)
		completed = true
	})
}
