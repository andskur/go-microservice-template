package middlewares

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"microservice-template/config"
)

func newTestRedis(t *testing.T) (*miniredis.Miniredis, goredis.UniversalClient) {
	t.Helper()
	srv := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{
		Addr:        srv.Addr(),
		MaxRetries:  -1, // fail fast in the "redis down" tests
		DialTimeout: 200 * time.Millisecond,
	})
	t.Cleanup(func() { _ = client.Close() })
	return srv, client
}

func redisRateLimitConfig(rps float64, burst int, failOpen bool) *config.RateLimitConfig {
	return &config.RateLimitConfig{
		Enabled:        true,
		Backend:        RateLimitBackendRedis,
		RequestsPerSec: rps,
		Burst:          burst,
		FailOpen:       failOpen,
	}
}

func newRedisRateLimiter(t *testing.T, cfg *config.RateLimitConfig, client goredis.UniversalClient) *RateLimiter {
	t.Helper()
	rl, err := NewRateLimiter(cfg, client)
	if err != nil {
		t.Fatalf("NewRateLimiter: %v", err)
	}
	return rl
}

func TestRedisRateLimit_BurstThenLimited(t *testing.T) {
	_, client := newTestRedis(t)
	h := newRedisRateLimiter(t, redisRateLimitConfig(1, 2, true), client).Middleware()(okHandler)

	for i := 0; i < 2; i++ {
		if code := doRequest(h, "/test", "192.168.1.1:1234", ""); code != http.StatusOK {
			t.Fatalf("request %d: got %d, want 200", i, code)
		}
	}
	if code := doRequest(h, "/test", "192.168.1.1:1234", ""); code != http.StatusTooManyRequests {
		t.Fatalf("over burst: got %d, want 429", code)
	}
	// Another client is not affected.
	if code := doRequest(h, "/test", "192.168.1.2:1234", ""); code != http.StatusOK {
		t.Fatalf("other client: got %d, want 200", code)
	}
}

func TestRedisRateLimit_SharedAcrossReplicas(t *testing.T) {
	_, client := newTestRedis(t)
	cfg := redisRateLimitConfig(1, 1, true)

	// Two independent limiters (two replicas) sharing one Redis.
	replicaA := newRedisRateLimiter(t, cfg, client).Middleware()(okHandler)
	replicaB := newRedisRateLimiter(t, cfg, client).Middleware()(okHandler)

	if code := doRequest(replicaA, "/test", "192.168.1.1:1234", ""); code != http.StatusOK {
		t.Fatalf("replica A: got %d, want 200", code)
	}
	if code := doRequest(replicaB, "/test", "192.168.1.1:1234", ""); code != http.StatusTooManyRequests {
		t.Fatalf("replica B: got %d, want 429 (limit must be shared)", code)
	}
}

func TestRedisRateLimit_Refills(t *testing.T) {
	srv, client := newTestRedis(t)
	rl := newRedisRateLimiter(t, redisRateLimitConfig(2, 1, true), client) // one request per 500ms

	start := time.Unix(1_700_000_000, 0)
	srv.SetTime(start)

	ctx := context.Background()
	if err := rl.allow(ctx, "k"); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := rl.allow(ctx, "k"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("second: got %v, want ErrRateLimited", err)
	}

	srv.SetTime(start.Add(600 * time.Millisecond))
	if err := rl.allow(ctx, "k"); err != nil {
		t.Fatalf("after refill: %v", err)
	}
}

func TestRedisRateLimit_ExemptPaths(t *testing.T) {
	srv, client := newTestRedis(t)
	h := newRedisRateLimiter(t, redisRateLimitConfig(1, 1, false), client).Middleware("/health")(okHandler)

	srv.Close() // health must not even touch Redis
	for i := 0; i < 3; i++ {
		if code := doRequest(h, "/health", "192.168.1.1:1234", ""); code != http.StatusOK {
			t.Fatalf("health %d: got %d, want 200", i, code)
		}
	}
}

func TestRedisRateLimit_BackendDown(t *testing.T) {
	tests := []struct {
		name     string
		wantCode int
		failOpen bool
	}{
		{name: "fail open allows", failOpen: true, wantCode: http.StatusOK},
		{name: "fail closed rejects with 503", failOpen: false, wantCode: http.StatusServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, client := newTestRedis(t)
			rl := newRedisRateLimiter(t, redisRateLimitConfig(1, 1, tt.failOpen), client)
			h := rl.Middleware()(okHandler)

			srv.Close()

			for i := 0; i < 3; i++ {
				if code := doRequest(h, "/test", "192.168.1.1:1234", ""); code != tt.wantCode {
					t.Fatalf("request %d: got %d, want %d", i, code, tt.wantCode)
				}
			}

			err := rl.AllowUser(context.Background(), "user-1")
			if tt.failOpen && err != nil {
				t.Fatalf("AllowUser fail open: %v", err)
			}
			if !tt.failOpen && !errors.Is(err, ErrRateLimitUnavailable) {
				t.Fatalf("AllowUser fail closed: got %v, want ErrRateLimitUnavailable", err)
			}
		})
	}
}

func TestRateLimiter_AllowUser(t *testing.T) {
	_, client := newTestRedis(t)

	backends := map[string]*RateLimiter{
		"memory": newRedisRateLimiter(t, &config.RateLimitConfig{Enabled: true, RequestsPerSec: 1, Burst: 1}, nil),
		"redis":  newRedisRateLimiter(t, redisRateLimitConfig(1, 1, true), client),
	}

	for name, rl := range backends {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			if err := rl.AllowUser(ctx, "alice-"+name); err != nil {
				t.Fatalf("first: %v", err)
			}
			if err := rl.AllowUser(ctx, "alice-"+name); !errors.Is(err, ErrRateLimited) {
				t.Fatalf("second: got %v, want ErrRateLimited", err)
			}
			if err := rl.AllowUser(ctx, "bob-"+name); err != nil {
				t.Fatalf("other user: %v", err)
			}
			// User and IP buckets are separate keys.
			if err := rl.allow(ctx, "ip:alice-"+name); err != nil {
				t.Fatalf("ip key: %v", err)
			}
			// Unknown user: not limited per user.
			for i := 0; i < 3; i++ {
				if err := rl.AllowUser(ctx, ""); err != nil {
					t.Fatalf("empty user: %v", err)
				}
			}
		})
	}
}

func TestRateLimiter_HealthCheck(t *testing.T) {
	srv, client := newTestRedis(t)
	ctx := context.Background()

	var nilLimiter *RateLimiter
	if err := nilLimiter.HealthCheck(ctx); err != nil {
		t.Fatalf("nil limiter: %v", err)
	}

	memory := newRedisRateLimiter(t, &config.RateLimitConfig{Enabled: true, RequestsPerSec: 1, Burst: 1}, client)
	redis := newRedisRateLimiter(t, redisRateLimitConfig(1, 1, true), client)

	if err := memory.HealthCheck(ctx); err != nil {
		t.Fatalf("memory backend: %v", err)
	}
	if err := redis.HealthCheck(ctx); err != nil {
		t.Fatalf("redis backend up: %v", err)
	}

	srv.Close()
	if err := memory.HealthCheck(ctx); err != nil {
		t.Fatalf("memory backend must ignore redis: %v", err)
	}
	if err := redis.HealthCheck(ctx); err == nil {
		t.Fatal("redis backend down: expected error")
	}
}

func TestNewRateLimiter_Backends(t *testing.T) {
	_, client := newTestRedis(t)

	tests := []struct {
		client    goredis.UniversalClient
		name      string
		backend   string
		wantErr   bool
		wantRedis bool
	}{
		{name: "default is memory", backend: ""},
		{name: "memory", backend: RateLimitBackendMemory},
		{name: "memory ignores client", backend: RateLimitBackendMemory, client: client},
		{name: "redis", backend: RateLimitBackendRedis, client: client, wantRedis: true},
		{name: "redis without client", backend: RateLimitBackendRedis, wantErr: true},
		{name: "unknown", backend: "memcached", client: client, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.RateLimitConfig{Enabled: true, RequestsPerSec: 10, Burst: 5, Backend: tt.backend}
			rl, err := NewRateLimiter(cfg, tt.client)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if !rl.Enabled() {
				t.Fatal("limiter should be enabled")
			}
			if _, isRedis := rl.backend.(*redisLimiter); isRedis != tt.wantRedis {
				t.Fatalf("backend = %T, wantRedis %v", rl.backend, tt.wantRedis)
			}
		})
	}

	// Disabled: no backend, everything allowed, even with backend=redis and no client.
	rl, err := NewRateLimiter(&config.RateLimitConfig{Backend: RateLimitBackendRedis}, nil)
	if err != nil || rl.Enabled() {
		t.Fatalf("disabled limiter: rl=%+v err=%v", rl, err)
	}
	if err := rl.AllowUser(context.Background(), "u"); err != nil {
		t.Fatalf("disabled AllowUser: %v", err)
	}
}
