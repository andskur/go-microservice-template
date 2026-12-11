package middlewares

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"microservice-template/config"
)

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
})

func newRateLimitHandler(t *testing.T, cfg *config.RateLimitConfig, exempt ...string) http.Handler {
	t.Helper()
	mw, err := RateLimit(cfg, exempt...)
	if err != nil {
		t.Fatalf("RateLimit: %v", err)
	}
	return mw(okHandler)
}

func doRequest(h http.Handler, path, remoteAddr, xff string) int {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
	req.RemoteAddr = remoteAddr
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code
}

func TestRateLimit_Disabled(t *testing.T) {
	h := newRateLimitHandler(t, &config.RateLimitConfig{Enabled: false})
	for i := 0; i < 10; i++ {
		if code := doRequest(h, "/test", "192.168.1.1:1234", ""); code != http.StatusOK {
			t.Fatalf("request %d: got %d, want 200", i, code)
		}
	}
}

func TestRateLimit_Enabled(t *testing.T) {
	h := newRateLimitHandler(t, &config.RateLimitConfig{Enabled: true, RequestsPerSec: 2, Burst: 2})

	for i := 0; i < 2; i++ {
		if code := doRequest(h, "/test", "192.168.1.1:1234", ""); code != http.StatusOK {
			t.Fatalf("request %d: got %d, want 200", i, code)
		}
	}
	if code := doRequest(h, "/test", "192.168.1.1:1234", ""); code != http.StatusTooManyRequests {
		t.Fatalf("got %d, want 429", code)
	}
}

func TestRateLimit_KeysOnIPNotPort(t *testing.T) {
	h := newRateLimitHandler(t, &config.RateLimitConfig{Enabled: true, RequestsPerSec: 1, Burst: 1})

	if code := doRequest(h, "/test", "192.168.1.1:1000", ""); code != http.StatusOK {
		t.Fatalf("first request: got %d, want 200", code)
	}
	// Same client, new source port (new TCP connection) must share the bucket.
	if code := doRequest(h, "/test", "192.168.1.1:2000", ""); code != http.StatusTooManyRequests {
		t.Fatalf("same IP, different port: got %d, want 429", code)
	}
	// IPv6 and IPv4-mapped forms are normalised.
	if code := doRequest(h, "/test", "[::ffff:192.168.1.1]:3000", ""); code != http.StatusTooManyRequests {
		t.Fatalf("IPv4-mapped IPv6 of same IP: got %d, want 429", code)
	}
}

func TestRateLimit_DifferentIPs(t *testing.T) {
	h := newRateLimitHandler(t, &config.RateLimitConfig{Enabled: true, RequestsPerSec: 1, Burst: 1})
	for _, addr := range []string{"192.168.1.1:1234", "192.168.1.2:1234", "[2001:db8::1]:1234"} {
		if code := doRequest(h, "/test", addr, ""); code != http.StatusOK {
			t.Fatalf("request from %s: got %d, want 200", addr, code)
		}
	}
}

func TestRateLimit_IgnoresForwardedForFromUntrustedPeer(t *testing.T) {
	h := newRateLimitHandler(t, &config.RateLimitConfig{
		Enabled: true, RequestsPerSec: 1, Burst: 1,
		TrustedProxies: []string{"10.0.0.0/8"}, TrustForwardedFor: true,
	})

	if code := doRequest(h, "/test", "203.0.113.7:1000", "198.51.100.1"); code != http.StatusOK {
		t.Fatalf("first request: got %d, want 200", code)
	}
	// Spoofing a different X-Forwarded-For from an untrusted peer must not help.
	if code := doRequest(h, "/test", "203.0.113.7:1001", "198.51.100.2"); code != http.StatusTooManyRequests {
		t.Fatalf("spoofed XFF from untrusted peer: got %d, want 429", code)
	}
}

func TestRateLimit_UsesRightMostUntrustedHopFromTrustedProxy(t *testing.T) {
	h := newRateLimitHandler(t, &config.RateLimitConfig{
		Enabled: true, RequestsPerSec: 1, Burst: 1,
		TrustedProxies: []string{"10.0.0.0/8", "192.0.2.10"}, TrustForwardedFor: true,
	})

	// Chain: client 198.51.100.1 -> 192.0.2.10 (trusted) -> 10.0.0.5 (trusted, peer).
	// The left-most entry is attacker-controlled and must be ignored.
	if code := doRequest(h, "/test", "10.0.0.5:1000", "1.1.1.1, 198.51.100.1, 192.0.2.10"); code != http.StatusOK {
		t.Fatalf("first request: got %d, want 200", code)
	}
	// Same real client, different spoofed left-most value: still limited.
	if code := doRequest(h, "/test", "10.0.0.6:1000", "2.2.2.2, 198.51.100.1, 192.0.2.10"); code != http.StatusTooManyRequests {
		t.Fatalf("same client behind proxies: got %d, want 429", code)
	}
	// A different real client behind the same proxies has its own bucket.
	if code := doRequest(h, "/test", "10.0.0.5:1000", "198.51.100.2, 192.0.2.10"); code != http.StatusOK {
		t.Fatalf("different client behind proxies: got %d, want 200", code)
	}
}

func TestRateLimit_ExemptPaths(t *testing.T) {
	h := newRateLimitHandler(t, &config.RateLimitConfig{Enabled: true, RequestsPerSec: 1, Burst: 1},
		"/health", "/api/v1/health")

	for i := 0; i < 5; i++ {
		for _, path := range []string{"/health", "/api/v1/health"} {
			if code := doRequest(h, path, "192.168.1.1:1234", ""); code != http.StatusOK {
				t.Fatalf("health request %d to %s: got %d, want 200", i, path, code)
			}
		}
	}
	// Health checks did not consume the client's tokens.
	if code := doRequest(h, "/test", "192.168.1.1:1234", ""); code != http.StatusOK {
		t.Fatalf("first non-exempt request: got %d, want 200", code)
	}
}

func TestRateLimit_EvictsIdleClients(t *testing.T) {
	rl := newMemoryLimiter(time.Minute)
	now := time.Unix(1_700_000_000, 0)
	rl.now = func() time.Time { return now }
	l := limit{rate: 1, period: time.Second, burst: 1}
	allowKey := func(key string) { _, _ = rl.allow(context.Background(), key, l) }

	allowKey("198.51.100.1")
	allowKey("198.51.100.2")
	if got := rl.size(); got != 2 {
		t.Fatalf("size = %d, want 2", got)
	}

	now = now.Add(45 * time.Second)
	allowKey("198.51.100.2") // keeps .2 alive
	now = now.Add(30 * time.Second)
	allowKey("198.51.100.3")

	// .1 idle 75s > 1m: evicted; .2 idle 30s and .3 new: kept.
	if got := rl.size(); got != 2 {
		t.Fatalf("size after sweep = %d, want 2", got)
	}
	rl.mu.Lock()
	_, stale := rl.clients["198.51.100.1"]
	rl.mu.Unlock()
	if stale {
		t.Fatal("idle client was not evicted")
	}
}

// A route whose period is longer than idle_ttl keeps its limit: the bucket is
// not evicted (and reset) while it is still refilling.
func TestRateLimit_EvictionKeepsLongPeriodLimits(t *testing.T) {
	rl := newMemoryLimiter(5 * time.Minute)
	now := time.Unix(1_700_000_000, 0)
	rl.now = func() time.Time { return now }
	l := limit{rate: 5, period: time.Hour, burst: 5}
	allow := func() bool {
		r, _ := rl.allow(context.Background(), "ip:createsignup:198.51.100.1", l)
		return r.allowed
	}

	for i := 0; i < 5; i++ {
		if !allow() {
			t.Fatalf("request %d: want allowed within the burst", i+1)
		}
	}
	if allow() {
		t.Fatal("6th request: want limited")
	}

	// Idle longer than idle_ttl, but only 6 minutes of a 12-minute token.
	now = now.Add(6 * time.Minute)
	if allow() {
		t.Fatal("after 6m idle: want still limited, the bucket must not be reset by eviction")
	}

	// Once the bucket is full again (1h), it may be evicted.
	now = now.Add(2 * time.Hour)
	allow()
	now = now.Add(2 * time.Hour)
	_, _ = rl.allow(context.Background(), "other", l)
	if got := rl.size(); got != 1 {
		t.Fatalf("size = %d, want 1 (the refilled idle bucket evicted)", got)
	}
}

func TestRateLimit_InvalidConfig(t *testing.T) {
	bad := []*config.RateLimitConfig{
		{Enabled: true, RequestsPerSec: 0, Burst: 1},
		{Enabled: true, RequestsPerSec: 1, Burst: 0},
		{Enabled: true, RequestsPerSec: 1, Burst: 1, IdleTTL: "soon"},
		{Enabled: true, RequestsPerSec: 1, Burst: 1, TrustedProxies: []string{"not-an-ip"}},
		{Enabled: true, RequestsPerSec: 1, Burst: 1, TrustedProxies: []string{"10.0.0.0/99"}},
		{Enabled: true, RequestsPerSec: 1, Burst: 1, Backend: "memcached"},
		// trusted_proxies without a client IP header or X-Forwarded-For does nothing.
		{Enabled: true, RequestsPerSec: 1, Burst: 1, TrustedProxies: []string{"10.0.0.0/8"}},
		{Enabled: true, RequestsPerSec: 1, Burst: 1, Backend: RateLimitBackendRedis}, // no redis client
		{Enabled: true, RequestsPerSec: 1, Burst: 1, Routes: map[string]*config.RateLimitRouteConfig{
			"x": {Rate: 1, Period: "never"},
		}},
		{Enabled: true, RequestsPerSec: 1, Burst: 1, Routes: map[string]*config.RateLimitRouteConfig{
			"x": {Rate: -1},
		}},
		{Enabled: true, RequestsPerSec: 1, Burst: 1, Routes: map[string]*config.RateLimitRouteConfig{
			"x": {Rate: 1, Match: "/no-method"},
		}},
		{Enabled: true, RequestsPerSec: 1, Burst: 1, Routes: map[string]*config.RateLimitRouteConfig{
			"a": {Rate: 1, Match: "POST /x"}, "b": {Rate: 2, Match: "post /x"},
		}},
	}
	for i, cfg := range bad {
		if _, err := RateLimit(cfg); err == nil {
			t.Errorf("case %d: expected error for %+v", i, cfg)
		}
	}
}
