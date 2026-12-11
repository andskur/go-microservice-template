package middlewares

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"microservice-template/config"
)

func newTestRequest(method, path string) *http.Request {
	return httptest.NewRequestWithContext(context.Background(), method, path, nil)
}

// testRequest describes one request in the table tests below.
type testRequest struct {
	header http.Header
	cookie *http.Cookie
	method string
	path   string
	remote string
}

func serve(h http.Handler, tr testRequest) *httptest.ResponseRecorder {
	method := tr.method
	if method == "" {
		method = http.MethodGet
	}
	path := tr.path
	if path == "" {
		path = "/test"
	}
	req := newTestRequest(method, path)
	req.RemoteAddr = tr.remote
	for k, v := range tr.header {
		req.Header[k] = v
	}
	if tr.cookie != nil {
		req.AddCookie(tr.cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// backends returns a memory and a Redis (miniredis) variant of cfg.
func backends(t *testing.T, cfg config.RateLimitConfig) map[string]func(...RateLimiterOption) *RateLimiter {
	t.Helper()
	_, client := newTestRedis(t)
	build := func(backend string, client goredis.UniversalClient) func(...RateLimiterOption) *RateLimiter {
		return func(opts ...RateLimiterOption) *RateLimiter {
			c := cfg
			c.Enabled = true
			c.Backend = backend
			rl, err := NewRateLimiter(&c, client, opts...)
			if err != nil {
				t.Fatalf("NewRateLimiter(%s): %v", backend, err)
			}
			return rl
		}
	}
	return map[string]func(...RateLimiterOption) *RateLimiter{
		"memory": build(RateLimitBackendMemory, nil),
		"redis":  build(RateLimitBackendRedis, client),
	}
}

func TestRateLimit_RetryAfterAndHeaders(t *testing.T) {
	// One request per 10s, burst 3.
	cfg := config.RateLimitConfig{RequestsPerSec: 0.1, Burst: 3, FailOpen: true}
	for name, build := range backends(t, cfg) {
		t.Run(name, func(t *testing.T) {
			h := build().Middleware()(okHandler)
			client := testRequest{remote: "192.0.2.1:1000"}

			for i, wantRemaining := range []string{"2", "1", "0"} {
				w := serve(h, client)
				if w.Code != http.StatusOK {
					t.Fatalf("request %d: got %d, want 200", i, w.Code)
				}
				if got := w.Header().Get(HeaderRateLimitLimit); got != "3" {
					t.Fatalf("request %d: %s = %q, want 3", i, HeaderRateLimitLimit, got)
				}
				if got := w.Header().Get(HeaderRateLimitRemaining); got != wantRemaining {
					t.Fatalf("request %d: %s = %q, want %s", i, HeaderRateLimitRemaining, got, wantRemaining)
				}
				if got := w.Header().Get(HeaderRetryAfter); got != "" {
					t.Fatalf("request %d: unexpected Retry-After %q", i, got)
				}
			}

			w := serve(h, client)
			if w.Code != http.StatusTooManyRequests {
				t.Fatalf("over limit: got %d, want 429", w.Code)
			}
			// The next token arrives in (up to) 10s; whole seconds, rounded up.
			if got := w.Header().Get(HeaderRetryAfter); got != "10" && got != "9" {
				t.Fatalf("Retry-After = %q, want 10 (or 9 if a second passed)", got)
			}
			if got := w.Header().Get(HeaderRateLimitRemaining); got != "0" {
				t.Fatalf("429 %s = %q, want 0", HeaderRateLimitRemaining, got)
			}
		})
	}
}

func TestRetryAfterSeconds(t *testing.T) {
	tests := map[time.Duration]int{
		0:                                     1,
		-time.Second:                          1,
		200 * time.Millisecond:                1,
		time.Second:                           1,
		time.Second + time.Microsecond:        1, // float noise is ignored
		time.Second + 2*time.Millisecond:      2,
		10*time.Second + 300*time.Microsecond: 10,
		59*time.Second + 500*time.Millisecond: 60,
	}
	for d, want := range tests {
		if got := RetryAfterSeconds(d); got != want {
			t.Errorf("RetryAfterSeconds(%v) = %d, want %d", d, got, want)
		}
	}
}

// testRoutes resolves the gateway-like routes used in the per-route tests.
func testRoutes(r *http.Request) (Route, bool) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/signups":
		return Route{ID: "createSignup", Method: r.Method, Path: "/signups"}, true
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/oracle/"):
		return Route{ID: "getOracle", Method: r.Method, Path: "/oracle/{id}"}, true
	case r.URL.Path == "/other":
		return Route{ID: "other", Method: r.Method, Path: "/other"}, true
	}
	return Route{}, false
}

func TestRateLimit_PerRoute(t *testing.T) {
	cfg := config.RateLimitConfig{
		RequestsPerSec: 1, Burst: 2, FailOpen: true,
		Routes: map[string]*config.RateLimitRouteConfig{
			// By name (= operationId, case-insensitive as viper lowercases keys).
			"createsignup": {Rate: 1, Period: "1m"},
			// By method + path template.
			"oracle_read": {Match: "get /oracle/{id}", Rate: 3, Period: "1s", Burst: 3},
			// Placeholder (registered default, rate 0): uses the default limit.
			"other": {},
		},
	}

	for name, build := range backends(t, cfg) {
		t.Run(name, func(t *testing.T) {
			h := build(WithRouteResolver(testRoutes)).Middleware()(okHandler)
			ip := "192.0.2.1:1000"
			expect := func(tr testRequest, want int, wantRetry string) {
				t.Helper()
				tr.remote = ip
				w := serve(h, tr)
				if w.Code != want {
					t.Fatalf("%s %s: got %d, want %d", tr.method, tr.path, w.Code, want)
				}
				if wantRetry != "" && w.Header().Get(HeaderRetryAfter) != wantRetry {
					t.Fatalf("%s %s: Retry-After = %q, want %s", tr.method, tr.path,
						w.Header().Get(HeaderRetryAfter), wantRetry)
				}
			}
			signup := testRequest{method: http.MethodPost, path: "/signups"}
			oracleA := testRequest{method: http.MethodGet, path: "/oracle/a"}
			oracleB := testRequest{method: http.MethodGet, path: "/oracle/b"}

			// createSignup: 1 per minute (burst defaults to rate).
			expect(signup, http.StatusOK, "")
			expect(signup, http.StatusTooManyRequests, "60")

			// GET /oracle/{id}: 3 at once, one bucket for every id.
			expect(oracleA, http.StatusOK, "")
			expect(oracleB, http.StatusOK, "")
			expect(oracleA, http.StatusOK, "")
			expect(oracleB, http.StatusTooManyRequests, "1")

			// Unlisted routes, placeholder routes and unknown paths share the
			// default bucket (burst 2), untouched by the routes above.
			expect(testRequest{path: "/other"}, http.StatusOK, "")
			expect(testRequest{path: "/unrouted"}, http.StatusOK, "")
			expect(testRequest{method: http.MethodPost, path: "/oracle/a"}, http.StatusTooManyRequests, "")
		})
	}
}

func TestRateLimit_NoResolverUsesDefault(t *testing.T) {
	rl, err := NewRateLimiter(&config.RateLimitConfig{
		Enabled: true, RequestsPerSec: 1, Burst: 1,
		Routes: map[string]*config.RateLimitRouteConfig{"createsignup": {Rate: 100}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := rl.Middleware()(okHandler)
	tr := testRequest{method: http.MethodPost, path: "/signups", remote: "192.0.2.1:1"}
	serve(h, tr)
	if w := serve(h, tr); w.Code != http.StatusTooManyRequests {
		t.Fatalf("got %d, want 429 from the default limit", w.Code)
	}
}

func TestRateLimit_SessionAndIP(t *testing.T) {
	cfg := config.RateLimitConfig{
		RequestsPerSec: 0.01, Burst: 2, FailOpen: true,
		Session: &config.RateLimitSessionConfig{Header: "X-Session-Id", Cookie: "cc_sid"},
	}
	withHeader := func(sid string) http.Header { return http.Header{"X-Session-Id": {sid}} }
	withCookie := func(sid string) *http.Cookie { return &http.Cookie{Name: "cc_sid", Value: sid} }
	codes := []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests}

	scenarios := []struct {
		name     string
		requests []testRequest
		want     []int
	}{
		{
			name: "rotating session ids do not lift the IP limit",
			requests: []testRequest{
				{remote: "192.0.2.1:1", header: withHeader("a")},
				{remote: "192.0.2.1:1", header: withHeader("b")},
				{remote: "192.0.2.1:1", header: withHeader("c")},
			},
			want: codes,
		},
		{
			name: "one session is limited across IPs (header)",
			requests: []testRequest{
				{remote: "198.51.100.1:1", header: withHeader("session-1")},
				{remote: "198.51.100.2:1", header: withHeader("session-1")},
				{remote: "198.51.100.3:1", header: withHeader("session-1")},
			},
			want: codes,
		},
		{
			name: "one session is limited across IPs (cookie)",
			requests: []testRequest{
				{remote: "203.0.113.1:1", cookie: withCookie("session-2")},
				{remote: "203.0.113.2:1", cookie: withCookie("session-2")},
				{remote: "203.0.113.3:1", cookie: withCookie("session-2")},
			},
			want: codes,
		},
		{
			name: "no session id: IP only",
			requests: []testRequest{
				{remote: "192.0.2.10:1"}, {remote: "192.0.2.11:1"}, {remote: "192.0.2.12:1"},
			},
			want: []int{http.StatusOK, http.StatusOK, http.StatusOK},
		},
	}

	for name, build := range backends(t, cfg) {
		for _, sc := range scenarios {
			t.Run(name+"/"+sc.name, func(t *testing.T) {
				h := build().Middleware()(okHandler)
				for i, tr := range sc.requests {
					w := serve(h, tr)
					if w.Code != sc.want[i] {
						t.Fatalf("request %d from %s: got %d, want %d", i, tr.remote, w.Code, sc.want[i])
					}
					if w.Code == http.StatusTooManyRequests && w.Header().Get(HeaderRetryAfter) == "" {
						t.Fatal("429 without Retry-After")
					}
				}
			})
		}
	}
}

func TestRateLimit_ClientIPHeaderFromTrustedProxy(t *testing.T) {
	cfg := config.RateLimitConfig{
		RequestsPerSec: 0.01, Burst: 1, FailOpen: true,
		ClientIPHeader: "Ali-Cdn-Real-Ip",
		TrustedProxies: []string{"10.0.0.0/8", "fd00::/8"},
	}
	cdn := func(ip string) http.Header { return http.Header{"Ali-Cdn-Real-Ip": {ip}} }

	for name, build := range backends(t, cfg) {
		t.Run(name, func(t *testing.T) {
			h := build().Middleware()(okHandler)
			steps := []struct {
				tr   testRequest
				name string
				want int
			}{
				{name: "client A via ingress", tr: testRequest{remote: "10.1.2.3:1", header: cdn("198.51.100.1")}, want: 200},
				{name: "client B via another ingress pod", tr: testRequest{remote: "10.9.9.9:1", header: cdn("198.51.100.2")}, want: 200},
				{name: "client A again", tr: testRequest{remote: "10.1.2.4:1", header: cdn("198.51.100.1")}, want: 429},
				{name: "client v6 via v6 ingress", tr: testRequest{remote: "[fd00::5]:1", header: cdn("2001:db8::1")}, want: 200},
				{name: "client v6 again", tr: testRequest{remote: "[fd00::6]:1", header: cdn("2001:db8::1")}, want: 429},
				// Untrusted peer: the header is ignored, the peer is the key.
				{name: "attacker", tr: testRequest{remote: "203.0.113.9:1", header: cdn("198.51.100.3")}, want: 200},
				{name: "attacker spoofs a new ip", tr: testRequest{remote: "203.0.113.9:2", header: cdn("198.51.100.4")}, want: 429},
				// And a spoofed header can't spend another client's budget.
				{name: "client C first request", tr: testRequest{remote: "10.1.2.3:1", header: cdn("198.51.100.3")}, want: 200},
			}
			for _, s := range steps {
				if w := serve(h, s.tr); w.Code != s.want {
					t.Fatalf("%s: got %d, want %d", s.name, w.Code, s.want)
				}
			}
		})
	}
}

func TestRedisRateLimit_KeyPrefix(t *testing.T) {
	tests := []struct {
		prefix *config.RateLimitRedisConfig
		name   string
		want   string
	}{
		{name: "default", want: "rl:ip:default:192.0.2.1"},
		{name: "empty uses default", prefix: &config.RateLimitRedisConfig{}, want: "rl:ip:default:192.0.2.1"},
		{name: "custom", prefix: &config.RateLimitRedisConfig{KeyPrefix: "staging:rl:"}, want: "staging:rl:ip:default:192.0.2.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, client := newTestRedis(t)
			cfg := redisRateLimitConfig(1, 1, true)
			cfg.Redis = tt.prefix
			serve(newRedisRateLimiter(t, cfg, client).Middleware()(okHandler), testRequest{remote: "192.0.2.1:1"})

			keys := srv.Keys()
			if len(keys) != 1 || keys[0] != tt.want {
				t.Fatalf("keys = %v, want [%s]", keys, tt.want)
			}
			if ttl := srv.TTL(tt.want); ttl <= 0 {
				t.Fatalf("key has no TTL (%v)", ttl)
			}
		})
	}
}

func TestRedisRateLimit_SharedAcrossReplicasPerRoute(t *testing.T) {
	_, client := newTestRedis(t)
	cfg := redisRateLimitConfig(100, 100, true)
	cfg.Routes = map[string]*config.RateLimitRouteConfig{"createsignup": {Rate: 2, Period: "1h"}}
	cfg.Session = &config.RateLimitSessionConfig{Header: "X-Session-Id"}

	replicaA := newRedisRateLimiter(t, cfg, client, WithRouteResolver(testRoutes)).Middleware()(okHandler)
	replicaB := newRedisRateLimiter(t, cfg, client, WithRouteResolver(testRoutes)).Middleware()(okHandler)

	signup := func(remote string) testRequest {
		return testRequest{method: http.MethodPost, path: "/signups", remote: remote,
			header: http.Header{"X-Session-Id": {"s-1"}}}
	}
	if w := serve(replicaA, signup("192.0.2.1:1")); w.Code != http.StatusOK {
		t.Fatalf("replica A: got %d", w.Code)
	}
	if w := serve(replicaB, signup("192.0.2.2:1")); w.Code != http.StatusOK {
		t.Fatalf("replica B: got %d", w.Code)
	}
	// Third request for the same session on either replica, from a fresh IP.
	w := serve(replicaA, signup("192.0.2.3:1"))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("replica A, session over limit: got %d, want 429", w.Code)
	}
	if got := w.Header().Get(HeaderRetryAfter); got != "1800" {
		t.Fatalf("Retry-After = %q, want 1800 (one request per 30m)", got)
	}
}
