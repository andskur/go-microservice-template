package middlewares

import (
	"net/http"
	"time"

	"microservice-template/pkg/logger"
)

// responseWriter wraps http.ResponseWriter to capture status code.
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func newResponseWriter(w http.ResponseWriter) *responseWriter {
	return &responseWriter{w, http.StatusOK}
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// Unwrap exposes the underlying writer to http.ResponseController.
func (rw *responseWriter) Unwrap() http.ResponseWriter {
	return rw.ResponseWriter
}

// Logger middleware logs HTTP requests and responses.
func Logger() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()

			// Wrap response writer to capture status code
			wrapped := newResponseWriter(w)

			// Process request
			next.ServeHTTP(wrapped, r)

			// Log request details
			duration := time.Since(start)
			logger.Log().Infof(
				"HTTP %s %s %d %s",
				r.Method,
				r.RequestURI,
				wrapped.statusCode,
				duration,
			)

			// Propagate captured status code to original ResponseWriter when wrapped differs.
			if wrapped.ResponseWriter != w && wrapped.statusCode != 0 {
				w.WriteHeader(wrapped.statusCode)
			}
		})
	}
}
