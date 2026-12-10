package middlewares

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStripAuthHeaders(t *testing.T) {
	tests := []struct {
		header string
		strip  bool
	}{
		{header: "X-Auth-User-Id", strip: true},
		{header: "x-auth-claims-bin", strip: true},
		{header: "X-AUTH-ROLES", strip: true},
		{header: "Authorization", strip: false},
		{header: "X-Authorization", strip: false},
		{header: "X-Request-Id", strip: false},
	}

	var got http.Header
	handler := StripAuthHeaders()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	}))

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	for _, tc := range tests {
		req.Header[tc.header] = []string{"value"} // raw key, as a client may send it
	}
	handler.ServeHTTP(httptest.NewRecorder(), req)

	for _, tc := range tests {
		_, present := got[tc.header]
		if present == tc.strip {
			t.Errorf("header %q present=%v, want stripped=%v", tc.header, present, tc.strip)
		}
	}
}
