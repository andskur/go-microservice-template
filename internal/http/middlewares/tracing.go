package middlewares

import (
	"context"
	"net/http"

	"github.com/go-openapi/runtime/middleware"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"
)

type (
	routeKey    struct{}
	originalKey struct{}
)

// routeHolder carries the matched swagger route from TraceRoute back up to
// the span name formatter of Tracing (otelhttp may re-run it after the handler).
type routeHolder struct {
	route string
}

// scrubbedHeaders are removed from the copy of the request otelhttp sees: they
// would become client.address and user_agent.original span attributes.
var scrubbedHeaders = []string{"X-Forwarded-For", "X-Real-Ip", "Forwarded", "User-Agent"}

// TracingOptions configures the HTTP tracing middleware.
type TracingOptions struct {
	// ExcludePaths are not traced (health).
	ExcludePaths []string
	// PublicEndpoint treats incoming trace context as untrusted (internet-facing
	// edge): every request starts a new root span (the remote parent is kept as
	// a link, so clients cannot force or suppress sampling) and incoming
	// baggage is dropped.
	PublicEndpoint bool
}

// Tracing starts an OpenTelemetry server span per request and extracts the
// incoming trace context (W3C traceparent) using the global TracerProvider and
// propagator. The HTTP module installs it only when tracing is enabled.
// Place it first in the chain so the other middlewares log with the span context.
//
// Privacy: otelhttp only sees a scrubbed shallow copy of the request (no query
// string, no client IP, no forwarding or User-Agent headers), so url.query,
// client.address, network.peer.address and user_agent.original are never
// recorded. The next handler still receives the original request, carrying
// the span context.
func Tracing(opts TracingOptions) func(http.Handler) http.Handler {
	excluded := make(map[string]struct{}, len(opts.ExcludePaths))
	for _, p := range opts.ExcludePaths {
		excluded[p] = struct{}{}
	}

	otelOpts := []otelhttp.Option{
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
	}
	if opts.PublicEndpoint {
		otelOpts = append(otelOpts, otelhttp.WithPublicEndpointFn(func(*http.Request) bool { return true }))
	}

	return func(next http.Handler) http.Handler {
		// Runs inside the span: hand the original request to next, with the
		// span context and the (possibly instrumented) body of the copy.
		inner := http.HandlerFunc(func(w http.ResponseWriter, scrubbed *http.Request) {
			orig, ok := scrubbed.Context().Value(originalKey{}).(*http.Request)
			if !ok {
				next.ServeHTTP(w, scrubbed)
				return
			}
			req := orig.WithContext(scrubbed.Context())
			req.Body = scrubbed.Body
			next.ServeHTTP(w, req)
		})
		traced := otelhttp.NewHandler(inner, "http.server", otelOpts...)

		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), routeKey{}, &routeHolder{})
			orig := r.WithContext(ctx)
			ctx = context.WithValue(ctx, originalKey{}, orig)
			traced.ServeHTTP(w, scrubRequest(orig.WithContext(ctx), opts.PublicEndpoint))
		})
	}
}

// scrubRequest returns a shallow copy of r without the parts otelhttp would
// record as personal data. With dropBaggage the baggage header is removed too,
// so untrusted baggage is not propagated to inner services.
func scrubRequest(r *http.Request, dropBaggage bool) *http.Request {
	c := *r
	if r.URL != nil {
		u := *r.URL
		u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", ""
		u.User = nil
		c.URL = &u
		c.RequestURI = u.EscapedPath()
	}
	c.RemoteAddr = ""
	c.Header = r.Header.Clone()
	if c.Header == nil {
		c.Header = http.Header{}
	}
	for _, h := range scrubbedHeaders {
		c.Header.Del(h)
	}
	if dropBaggage {
		c.Header.Del("Baggage")
	}
	return &c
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
