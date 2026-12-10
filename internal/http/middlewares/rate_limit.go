package middlewares

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"microservice-template/config"
	"microservice-template/pkg/logger"
)

// Rate limit backends (http.rate_limit.backend).
const (
	// RateLimitBackendMemory keeps one token bucket per key in process memory (per replica).
	RateLimitBackendMemory = "memory"
	// RateLimitBackendRedis keeps limits in Redis (GCRA) so they hold across replicas.
	RateLimitBackendRedis = "redis"
)

const (
	// defaultRateLimitIdleTTL is used when http.rate_limit.idle_ttl is not set.
	defaultRateLimitIdleTTL = 5 * time.Minute
	// backendFailureLogInterval throttles "backend unavailable" log lines.
	backendFailureLogInterval = 10 * time.Second
	// rateLimitHealthTimeout bounds HealthCheck when the caller sets no deadline.
	rateLimitHealthTimeout = 2 * time.Second
)

var (
	// ErrRateLimited is returned when the key has exhausted its budget.
	ErrRateLimited = errors.New("rate limit exceeded")
	// ErrRateLimitUnavailable is returned when the backend fails and fail_open is false.
	ErrRateLimitUnavailable = errors.New("rate limit backend unavailable")
)

// limiterBackend decides whether one more request for key may proceed.
type limiterBackend interface {
	allow(ctx context.Context, key string) (bool, error)
}

// RateLimiter limits requests per key (client IP, user ID) with a memory or
// Redis backend. A disabled RateLimiter (or a nil one) allows everything.
type RateLimiter struct {
	backend        limiterBackend
	redis          goredis.UniversalClient // set for the redis backend (health checks)
	trusted        []netip.Prefix
	lastFailureLog atomic.Int64
	failOpen       bool
}

// NewRateLimiter builds a RateLimiter from cfg. client is required when
// cfg.Backend is "redis" and ignored otherwise; it may be nil.
func NewRateLimiter(cfg *config.RateLimitConfig, client goredis.UniversalClient) (*RateLimiter, error) {
	if cfg == nil || !cfg.Enabled {
		return &RateLimiter{}, nil
	}

	if cfg.RequestsPerSec <= 0 {
		return nil, fmt.Errorf("rate_limit.requests_per_sec must be > 0, got %v", cfg.RequestsPerSec)
	}
	if cfg.Burst <= 0 {
		return nil, fmt.Errorf("rate_limit.burst must be > 0, got %d", cfg.Burst)
	}

	trusted, err := parseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return nil, err
	}

	rl := &RateLimiter{trusted: trusted, failOpen: cfg.FailOpen}

	switch cfg.Backend {
	case "", RateLimitBackendMemory:
		idleTTL, err := parseIdleTTL(cfg.IdleTTL)
		if err != nil {
			return nil, err
		}
		rl.backend = newMemoryLimiter(cfg.RequestsPerSec, cfg.Burst, idleTTL)
	case RateLimitBackendRedis:
		if client == nil {
			return nil, errors.New("http.rate_limit.backend=redis requires the redis module (set redis.enabled=true)")
		}
		backend, err := newRedisLimiter(client, cfg.RequestsPerSec, cfg.Burst)
		if err != nil {
			return nil, err
		}
		rl.backend = backend
		rl.redis = client
	default:
		return nil, fmt.Errorf("rate_limit.backend must be %q or %q, got %q",
			RateLimitBackendMemory, RateLimitBackendRedis, cfg.Backend)
	}

	return rl, nil
}

// RateLimit returns the per-client-IP middleware for the in-memory backend.
// It is a shortcut for NewRateLimiter(cfg, nil) followed by Middleware.
func RateLimit(cfg *config.RateLimitConfig, exemptPaths ...string) (func(http.Handler) http.Handler, error) {
	rl, err := NewRateLimiter(cfg, nil)
	if err != nil {
		return nil, err
	}
	return rl.Middleware(exemptPaths...), nil
}

// Enabled reports whether requests are limited.
func (rl *RateLimiter) Enabled() bool {
	return rl != nil && rl.backend != nil
}

// Middleware returns a middleware that limits requests per client IP.
//
// Clients are keyed by IP address (the port of RemoteAddr is ignored). The
// X-Forwarded-For header is only honored when the direct peer is a trusted
// proxy; the client is then the right-most address in the header that is not
// itself a trusted proxy. Requests to exemptPaths (e.g. health checks) are
// never limited. Over-limit requests get 429; backend failures get 503 unless
// fail_open is set.
func (rl *RateLimiter) Middleware(exemptPaths ...string) func(http.Handler) http.Handler {
	if !rl.Enabled() {
		return func(next http.Handler) http.Handler { return next }
	}

	exempt := make(map[string]struct{}, len(exemptPaths))
	for _, p := range exemptPaths {
		exempt[p] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := exempt[r.URL.Path]; ok {
				next.ServeHTTP(w, r)
				return
			}

			switch err := rl.allow(r.Context(), "ip:"+rl.clientIP(r)); {
			case err == nil:
				next.ServeHTTP(w, r)
			case errors.Is(err, ErrRateLimited):
				writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
			default:
				writeJSONError(w, http.StatusServiceUnavailable, "rate limit backend unavailable")
			}
		})
	}
}

// AllowUser applies the limit to an authenticated user ID. It returns nil,
// ErrRateLimited or an error wrapping ErrRateLimitUnavailable.
func (rl *RateLimiter) AllowUser(ctx context.Context, userID string) error {
	if userID == "" {
		return nil
	}
	return rl.allow(ctx, "user:"+userID)
}

// HealthCheck pings Redis for the redis backend; other backends are always healthy.
func (rl *RateLimiter) HealthCheck(ctx context.Context) error {
	if rl == nil || rl.redis == nil {
		return nil
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, rateLimitHealthTimeout)
		defer cancel()
	}
	if err := rl.redis.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	return nil
}

// allow checks key against the backend and applies the fail-open policy.
func (rl *RateLimiter) allow(ctx context.Context, key string) error {
	if !rl.Enabled() {
		return nil
	}

	ok, err := rl.backend.allow(ctx, key)
	if err != nil {
		if rl.failOpen {
			rl.logFailure("rate limit backend error, allowing request (fail_open): %v", err)
			return nil
		}
		rl.logFailure("rate limit backend error, rejecting request: %v", err)
		return fmt.Errorf("%w: %w", ErrRateLimitUnavailable, err)
	}
	if !ok {
		return ErrRateLimited
	}
	return nil
}

// logFailure logs at most once per backendFailureLogInterval to avoid
// flooding the log while the backend is down.
func (rl *RateLimiter) logFailure(format string, err error) {
	now := time.Now().UnixNano()
	last := rl.lastFailureLog.Load()
	if now-last < int64(backendFailureLogInterval) || !rl.lastFailureLog.CompareAndSwap(last, now) {
		return
	}
	logger.Log().Warnf(format, err)
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = fmt.Fprintf(w, `{"code":%d,"message":%q}`, code, msg)
}

func parseIdleTTL(value string) (time.Duration, error) {
	if value == "" {
		return defaultRateLimitIdleTTL, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("rate_limit.idle_ttl must be a positive duration, got %q", value)
	}
	return d, nil
}

// parseTrustedProxies accepts IP addresses and CIDR prefixes.
func parseTrustedProxies(values []string) ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if strings.Contains(v, "/") {
			p, err := netip.ParsePrefix(v)
			if err != nil {
				return nil, fmt.Errorf("rate_limit.trusted_proxies: invalid CIDR %q: %w", v, err)
			}
			prefixes = append(prefixes, p.Masked())
			continue
		}
		addr, err := netip.ParseAddr(v)
		if err != nil {
			return nil, fmt.Errorf("rate_limit.trusted_proxies: invalid IP %q: %w", v, err)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes, nil
}

func (rl *RateLimiter) isTrusted(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range rl.trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// clientIP returns the client IP used as rate limiting key.
func (rl *RateLimiter) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr // no port (e.g. unix socket or tests)
	}

	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	peer = peer.Unmap()

	if len(rl.trusted) == 0 || !rl.isTrusted(peer) {
		return peer.String()
	}

	// The peer is a trusted proxy: walk X-Forwarded-For from the right and
	// return the first hop that is not a trusted proxy.
	hops := forwardedFor(r.Header.Values("X-Forwarded-For"))
	client := peer
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(hops[i])
		if err != nil {
			// Malformed entry appended by a trusted proxy: stop here and use
			// the last address we could trust.
			break
		}
		addr = addr.Unmap()
		client = addr
		if !rl.isTrusted(addr) {
			break
		}
	}
	return client.String()
}

// forwardedFor flattens (possibly repeated) X-Forwarded-For headers.
func forwardedFor(values []string) []string {
	var hops []string
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				hops = append(hops, part)
			}
		}
	}
	return hops
}
