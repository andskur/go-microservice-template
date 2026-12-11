package middlewares

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"microservice-template/internal/metrics"
)

func TestMetrics_NilIsPassthrough(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := Metrics(nil, func(*http.Request) string { return "unused" })(next)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if rec.Code != http.StatusTeapot {
		t.Fatalf("got %d, want %d", rec.Code, http.StatusTeapot)
	}
}

func TestMetrics_RecordsRouteTemplate(t *testing.T) {
	reg := prometheus.NewRegistry()
	hm, err := metrics.NewHTTPMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}

	route := func(r *http.Request) string {
		if strings.HasPrefix(r.URL.Path, "/users/") {
			return "/users/{id}"
		}
		return metrics.UnmatchedRoute
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/boom":
			w.WriteHeader(http.StatusInternalServerError)
		case "/users/1", "/users/2":
			_, _ = w.Write([]byte("ok")) // implicit 200
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	h := Metrics(hm, route)(next)

	for _, p := range []string{"/users/1", "/users/2", "/users/boom", "/nope"} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, p, nil)
		h.ServeHTTP(httptest.NewRecorder(), req)
	}

	want := `
# HELP http_requests_total Total number of HTTP requests by method, route template and status code.
# TYPE http_requests_total counter
http_requests_total{code="200",method="GET",route="/users/{id}"} 2
http_requests_total{code="404",method="GET",route="unmatched"} 1
http_requests_total{code="500",method="GET",route="/users/{id}"} 1
# HELP http_request_errors_total Total number of HTTP requests answered with a 5xx status code.
# TYPE http_request_errors_total counter
http_request_errors_total{method="GET",route="/users/{id}"} 1
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want),
		"http_requests_total", "http_request_errors_total"); err != nil {
		t.Fatal(err)
	}

	// Raw IDs must never become label values.
	if n := testutil.CollectAndCount(reg, "http_request_duration_seconds"); n != 2 {
		t.Errorf("expected 2 latency series (route template + unmatched), got %d", n)
	}
}

// TestMetrics_CountsRecoveredPanicAs500 pins the chain order used in the HTTP module:
// Metrics must wrap Recovery so a recovered panic is recorded as a 500.
func TestMetrics_CountsRecoveredPanicAs500(t *testing.T) {
	reg := prometheus.NewRegistry()
	hm, err := metrics.NewHTTPMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}

	panicking := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })
	route := func(*http.Request) string { return "/panic" }
	h := Metrics(hm, route)(Recovery()(panicking))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/panic", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("got %d, want %d", rec.Code, http.StatusInternalServerError)
	}

	want := `
# HELP http_requests_total Total number of HTTP requests by method, route template and status code.
# TYPE http_requests_total counter
http_requests_total{code="500",method="GET",route="/panic"} 1
# HELP http_request_errors_total Total number of HTTP requests answered with a 5xx status code.
# TYPE http_request_errors_total counter
http_request_errors_total{method="GET",route="/panic"} 1
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want),
		"http_requests_total", "http_request_errors_total"); err != nil {
		t.Fatal(err)
	}
}
