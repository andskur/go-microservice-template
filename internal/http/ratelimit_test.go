package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	oaerrors "github.com/go-openapi/errors"
	"github.com/go-openapi/runtime"
	"github.com/go-openapi/strfmt"
	goredis "github.com/redis/go-redis/v9"

	"microservice-template/config"
	"microservice-template/internal/http/middlewares"
	"microservice-template/internal/http/models"
)

func newTestRedisClient(t *testing.T) (*miniredis.Miniredis, goredis.UniversalClient) {
	t.Helper()
	srv := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: srv.Addr(), MaxRetries: -1, DialTimeout: 200 * time.Millisecond})
	t.Cleanup(func() { _ = client.Close() })
	return srv, client
}

func redisRateLimitHTTPConfig(failOpen bool) *config.HTTPConfig {
	cfg := lifecycleConfig()
	cfg.RateLimit = &config.RateLimitConfig{
		Enabled:        true,
		Backend:        middlewares.RateLimitBackendRedis,
		RequestsPerSec: 1,
		Burst:          1,
		FailOpen:       failOpen,
	}
	return cfg
}

func TestModule_Init_RedisBackendRequiresRedis(t *testing.T) {
	m := NewModule(redisRateLimitHTTPConfig(true), &mockService{}, nil)
	err := m.Init(context.Background())
	if err == nil || !strings.Contains(err.Error(), "redis.enabled=true") {
		t.Fatalf("Init error = %v, want hint about redis.enabled=true", err)
	}
}

func TestModule_RateLimitPerUserAcrossIPs(t *testing.T) {
	_, client := newTestRedisClient(t)

	m := NewModule(redisRateLimitHTTPConfig(true), &mockService{}, nil, WithRedis(client))
	if err := m.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}

	// Mock auth maps every token to the same user; requests come from
	// different IPs, so only the per-user limit can reject the second one.
	do := func(remote string) int {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
			"/api/v1/users?email=user@example.com", nil)
		req.RemoteAddr = remote
		req.Header.Set("Authorization", "Bearer token")
		w := httptest.NewRecorder()
		m.handler.ServeHTTP(w, req)
		return w.Code
	}

	if code := do("198.51.100.1:1000"); code == http.StatusTooManyRequests {
		t.Fatalf("first request: got 429")
	}
	if code := do("198.51.100.2:1000"); code != http.StatusTooManyRequests {
		t.Fatalf("same user, other IP: got %d, want 429", code)
	}

	// Public health endpoints are never limited (no IP limit, no user limit).
	for i := 0; i < 3; i++ {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, HealthAliasPath, nil)
		req.RemoteAddr = "198.51.100.1:1000"
		w := httptest.NewRecorder()
		m.handler.ServeHTTP(w, req)
		if w.Code == http.StatusTooManyRequests {
			t.Fatalf("health request %d was rate limited", i)
		}
	}
}

func TestModule_RedisDownFailOpen_HealthUnaffected(t *testing.T) {
	srv, client := newTestRedisClient(t)
	ctx := context.Background()

	m := NewModule(redisRateLimitHTTPConfig(true), &mockService{}, nil, WithRedis(client))
	if err := m.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(ctx) })

	srv.Close() // Redis outage

	// fail_open: the HTTP module stays healthy (pods stay in rotation) ...
	if err := m.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck with redis down = %v, want nil (redis health belongs to the redis module)", err)
	}
	// ... and requests are served without limits.
	for i := 0; i < 3; i++ {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/users?email=user@example.com", nil)
		req.RemoteAddr = "198.51.100.1:1000"
		req.Header.Set("Authorization", "Bearer token")
		w := httptest.NewRecorder()
		m.handler.ServeHTTP(w, req)
		// (The template handler itself answers 503 without a gRPC client.)
		if w.Code == http.StatusTooManyRequests || strings.Contains(w.Body.String(), "rate limit") {
			t.Fatalf("request %d with redis down (fail open): got %d %s", i, w.Code, w.Body.String())
		}
	}
}

func TestModule_RateLimitPerRouteWithSwaggerRouter(t *testing.T) {
	tests := map[string]*config.RateLimitRouteConfig{
		"getuserbyemail": {Rate: 2, Period: "1m"},                      // by operationId
		"users_lookup":   {Match: "GET /users", Rate: 2, Period: "1m"}, // by method + path template
	}
	for name, route := range tests {
		t.Run(name, func(t *testing.T) {
			_, client := newTestRedisClient(t)
			cfg := redisRateLimitHTTPConfig(true)
			cfg.RateLimit.RequestsPerSec = 1000 // the default limit never bites here
			cfg.RateLimit.Burst = 1000
			cfg.RateLimit.Routes = map[string]*config.RateLimitRouteConfig{name: route}

			m := NewModule(cfg, &mockService{}, nil, WithRedis(client))
			if err := m.Init(context.Background()); err != nil {
				t.Fatalf("Init: %v", err)
			}

			do := func(remote, path string) *httptest.ResponseRecorder {
				req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
				req.RemoteAddr = remote
				req.Header.Set("Authorization", "Bearer token")
				w := httptest.NewRecorder()
				m.handler.ServeHTTP(w, req)
				return w
			}

			const users = "/api/v1/users?email=user@example.com"
			for i := 0; i < 2; i++ {
				if w := do("198.51.100.1:1", users); w.Code == http.StatusTooManyRequests {
					t.Fatalf("request %d: got 429", i)
				}
			}
			// The route budget (2/min) is spent by IP in the middleware.
			w := do("198.51.100.1:1", users)
			if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "30" {
				t.Fatalf("IP over route limit: got %d Retry-After %q, want 429 and 30",
					w.Code, w.Header().Get("Retry-After"))
			}
			// From a new IP the per-user check (authorizer) rejects on the
			// same route budget, also with Retry-After.
			w = do("198.51.100.2:1", users)
			if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "30" {
				t.Fatalf("user over route limit: got %d Retry-After %q, want 429 and 30",
					w.Code, w.Header().Get("Retry-After"))
			}
			// Unknown paths use the default bucket.
			if w := do("198.51.100.1:1", "/api/v1/nope"); w.Code == http.StatusTooManyRequests {
				t.Fatalf("unrouted path: got 429")
			}
		})
	}
}

func TestRateLimitAuthorizer(t *testing.T) {
	user := func(id string) *models.User { return &models.User{UUID: strfmt.UUID(id)} }
	denyAll := runtime.AuthorizerFunc(func(*http.Request, any) error {
		return oaerrors.New(http.StatusForbidden, "forbidden")
	})

	srv, client := newTestRedisClient(t)
	failClosed, err := middlewares.NewRateLimiter(&config.RateLimitConfig{
		Enabled: true, Backend: middlewares.RateLimitBackendRedis, RequestsPerSec: 1, Burst: 1,
	}, client)
	if err != nil {
		t.Fatal(err)
	}
	srv.Close() // backend down for failClosed

	memory, err := middlewares.NewRateLimiter(&config.RateLimitConfig{Enabled: true, RequestsPerSec: 1, Burst: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		next      runtime.Authorizer
		rl        *middlewares.RateLimiter
		principal any
		name      string
		wantCodes []int // per call; 0 = allowed
	}{
		{name: "user limited after burst", rl: memory, principal: user("u-1"), wantCodes: []int{0, 429}},
		{name: "other user has own bucket", rl: memory, principal: user("u-2"), wantCodes: []int{0, 429}},
		{name: "unknown principal not limited", rl: memory, principal: "anonymous", wantCodes: []int{0, 0, 0}},
		{name: "inner authorizer runs first", rl: memory, next: denyAll, principal: user("u-3"), wantCodes: []int{403, 403}},
		{name: "backend down, fail closed", rl: failClosed, principal: user("u-4"), wantCodes: []int{503}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			authz := rateLimitAuthorizer(tt.next, tt.rl)
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
			for i, want := range tt.wantCodes {
				err := authz.Authorize(req, tt.principal)
				if want == 0 {
					if err != nil {
						t.Fatalf("call %d: unexpected error %v", i, err)
					}
					continue
				}
				var apiErr oaerrors.Error
				if !errors.As(err, &apiErr) || int(apiErr.Code()) != want {
					t.Fatalf("call %d: error = %v, want code %d", i, err, want)
				}

				// The served error carries Retry-After only for 429.
				w := httptest.NewRecorder()
				serveErrorWithRetryAfter(oaerrors.ServeError)(w, req, err)
				if w.Code != want {
					t.Fatalf("call %d: served %d, want %d", i, w.Code, want)
				}
				if got := w.Header().Get("Retry-After"); (want == 429) != (got != "") {
					t.Fatalf("call %d: Retry-After = %q for %d", i, got, want)
				}
			}
		})
	}
}
