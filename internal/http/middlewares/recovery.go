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
// authentication) can add the user ID to the report.
func Recovery(rep reporter.ErrorReporter) func(http.Handler) http.Handler {
	rep = reporter.OrNop(rep)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := reporter.WithScope(r.Context())
			reporter.SetTag(ctx, "transport", "http")
			reporter.SetTag(ctx, "http.method", r.Method)
			reporter.SetTag(ctx, "http.path", r.URL.Path)
			r = r.WithContext(ctx)

			defer func() {
				if err := recover(); err != nil {
					// Log the panic with stack trace
					logger.Log().Errorf("panic recovered: %v\nStack trace:\n%s", err, debug.Stack())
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
