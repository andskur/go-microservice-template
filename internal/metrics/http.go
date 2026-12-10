package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// UnmatchedRoute is the route label used for requests that match no route
// template, so unknown paths cannot create new time series.
const UnmatchedRoute = "unmatched"

// Label names of the HTTP metrics.
const (
	labelMethod = "method"
	labelRoute  = "route"
	labelCode   = "code"
)

// HTTPMetrics holds the HTTP server instrumentation.
//
// A nil *HTTPMetrics is valid and records nothing, so transports can call it
// unconditionally when metrics are disabled.
type HTTPMetrics struct {
	requests *prometheus.CounterVec
	errors   *prometheus.CounterVec
	duration *prometheus.HistogramVec
	inFlight prometheus.Gauge
}

// NewHTTPMetrics creates the HTTP collectors and registers them on reg.
func NewHTTPMetrics(reg prometheus.Registerer) (*HTTPMetrics, error) {
	m := &HTTPMetrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total number of HTTP requests by method, route template and status code.",
		}, []string{labelMethod, labelRoute, labelCode}),
		errors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_request_errors_total",
			Help: "Total number of HTTP requests answered with a 5xx status code.",
		}, []string{labelMethod, labelRoute}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request latency by method and route template.",
			Buckets: prometheus.DefBuckets,
		}, []string{labelMethod, labelRoute}),
		inFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "http_requests_in_flight",
			Help: "Number of HTTP requests currently being served.",
		}),
	}

	for _, c := range []prometheus.Collector{m.requests, m.errors, m.duration, m.inFlight} {
		if err := reg.Register(c); err != nil {
			return nil, err
		}
	}

	return m, nil
}

// Begin marks the start of a request; call the returned function with the
// route template and status code when the request is done. Nil-safe.
func (m *HTTPMetrics) Begin() func(method, route string, code int) {
	if m == nil {
		return func(string, string, int) {}
	}

	start := time.Now()
	m.inFlight.Inc()

	return func(method, route string, code int) {
		m.inFlight.Dec()
		m.Observe(method, route, code, time.Since(start))
	}
}

// Observe records a finished request. Nil-safe.
func (m *HTTPMetrics) Observe(method, route string, code int, duration time.Duration) {
	if m == nil {
		return
	}

	method = normalizeMethod(method)
	m.requests.WithLabelValues(method, route, strconv.Itoa(code)).Inc()
	m.duration.WithLabelValues(method, route).Observe(duration.Seconds())
	if code >= http.StatusInternalServerError {
		m.errors.WithLabelValues(method, route).Inc()
	}
}

// normalizeMethod bounds the method label to the standard HTTP methods.
func normalizeMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace:
		return method
	default:
		return "OTHER"
	}
}
