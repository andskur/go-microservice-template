package middlewares

import (
	"net/http"

	"microservice-template/internal/metrics"
)

// RouteFunc resolves the route template of a request (e.g. "/api/v1/users/{id}").
// It must return a bounded set of values; use metrics.UnmatchedRoute for
// requests that match no route.
type RouteFunc func(r *http.Request) string

// Metrics records request count, errors and latency per method, route
// template and status code. With nil m (metrics disabled) it is a passthrough.
func Metrics(m *metrics.HTTPMetrics, route RouteFunc) func(http.Handler) http.Handler {
	if m == nil {
		return func(next http.Handler) http.Handler { return next }
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			done := m.Begin()
			// Resolve before serving: inner handlers may rewrite the path.
			tmpl := route(r)
			wrapped := newResponseWriter(w)

			next.ServeHTTP(wrapped, r)

			done(r.Method, tmpl, wrapped.statusCode)
		})
	}
}
