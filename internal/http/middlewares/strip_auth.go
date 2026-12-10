package middlewares

import (
	"net/http"
	"strings"

	"microservice-template/internal/auth"
)

// StripAuthHeaders removes inbound headers named like the principal metadata
// keys (prefix "X-Auth-", e.g. X-Auth-User-Id). The principal forwarded to
// downstream gRPC services comes only from token validation; this middleware
// makes sure clients cannot inject or spoof it through HTTP headers.
func StripAuthHeaders() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for name := range r.Header {
				if strings.HasPrefix(strings.ToLower(name), auth.MetadataPrefix) {
					delete(r.Header, name) // exact key: Del would canonicalize it
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
