package middlewares

import (
	"net/http"
	"runtime/debug"

	"microservice-template/internal/reporter"
	"microservice-template/pkg/logger"
)

// Recovery middleware recovers from panics, reports them to rep (nil = not
// reported) and returns a 500 Internal Server Error.
//
// It attaches a reporter.Scope to the request context so inner layers (e.g.
// authentication) can add the user ID to the report. route resolves the
// request's route template (e.g. /api/v1/users/{id}) for the http.path tag, so
// path parameter values are never reported; nil = no http.path tag. The raw
// URL path is never reported.
func Recovery(rep reporter.ErrorReporter, route func(*http.Request) string) func(http.Handler) http.Handler {
	rep = reporter.OrNop(rep)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := reporter.WithScope(r.Context())
			reporter.SetTag(ctx, "transport", "http")
			reporter.SetTag(ctx, "http.method", r.Method)
			r = r.WithContext(ctx)

			defer func() {
				if err := recover(); err != nil {
					// Log the panic with stack trace
					logger.Log().Errorf("panic recovered: %v\nStack trace:\n%s", err, debug.Stack())
					if route != nil {
						reporter.SetTag(ctx, "http.path", route(r))
					}
					rep.Recover(ctx, err)

					// Return 500 error
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"code":500,"message":"internal server error"}`))
				}
			}()

			next.ServeHTTP(w, r)
		})
	}
}
