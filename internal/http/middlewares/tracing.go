package middlewares

import (
	"context"
	"net/http"

	"github.com/go-openapi/runtime/middleware"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"
)

type routeKey struct{}

// routeHolder carries the matched swagger route from TraceRoute back up to
// the span name formatter of Tracing (otelhttp may re-run it after the handler).
type routeHolder struct {
	route string
}

// Tracing starts an OpenTelemetry server span per request and extracts the
// incoming trace context (W3C traceparent) using the global TracerProvider and
// propagator. The HTTP module installs it only when tracing is enabled.
// Requests to excludePaths (health) are not traced.
// Place it first in the chain so the other middlewares log with the span context.
func Tracing(excludePaths ...string) func(http.Handler) http.Handler {
	excluded := make(map[string]struct{}, len(excludePaths))
	for _, p := range excludePaths {
		excluded[p] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		traced := otelhttp.NewHandler(next, "http.server",
			otelhttp.WithFilter(func(r *http.Request) bool {
				_, skip := excluded[r.URL.Path]
				return !skip
			}),
			// "<METHOD> <route>" once TraceRoute matched it, else just the
			// method, to keep span names low-cardinality.
			otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
				if h, ok := r.Context().Value(routeKey{}).(*routeHolder); ok && h.route != "" {
					return r.Method + " " + h.route
				}
				return r.Method
			}),
		)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), routeKey{}, &routeHolder{})
			traced.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// TraceRoute names the server span "<METHOD> <route>" (e.g. "GET /api/v1/users")
// and sets http.route once go-swagger has matched the route. Pass it as the
// builder to the generated API's Serve, which runs it after routing.
func TraceRoute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if route := middleware.MatchedRouteFrom(r); route != nil {
			// PathPattern already includes the swagger basePath.
			if span := trace.SpanFromContext(r.Context()); span.IsRecording() {
				span.SetName(r.Method + " " + route.PathPattern)
				span.SetAttributes(semconv.HTTPRoute(route.PathPattern))
			}
			if h, ok := r.Context().Value(routeKey{}).(*routeHolder); ok {
				h.route = route.PathPattern
			}
		}
		next.ServeHTTP(w, r)
	})
}
