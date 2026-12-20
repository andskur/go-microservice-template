package middlewares

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"microservice-template/config"
	"microservice-template/internal/http/clientip"
	"microservice-template/pkg/logger"
)

// Rate limit backends (http.rate_limit.backend).
const (
	// RateLimitBackendMemory keeps one token bucket per key in process memory (per replica).
	RateLimitBackendMemory = "memory"
	// RateLimitBackendRedis keeps limits in Redis (GCRA) so they hold across replicas.
	RateLimitBackendRedis = "redis"
)

// Rate limit response headers.
const (
	HeaderRetryAfter         = "Retry-After"
	HeaderRateLimitLimit     = "X-RateLimit-Limit"
	HeaderRateLimitRemaining = "X-RateLimit-Remaining"
)

const (
	// defaultRateLimitIdleTTL is used when http.rate_limit.idle_ttl is not set.
	defaultRateLimitIdleTTL = 5 * time.Minute
	// defaultRoutePeriod is used when http.rate_limit.routes.<name>.period is not set.
	defaultRoutePeriod = time.Second
	// defaultRedisKeyPrefix is used when http.rate_limit.redis.key_prefix is not set.
	defaultRedisKeyPrefix = "rl:"
	// defaultRouteName is the bucket shared by routes without their own limit.
	defaultRouteName = "default"
	// backendFailureLogInterval throttles "backend unavailable" log lines.
	backendFailureLogInterval = 10 * time.Second
)

var (
	// ErrRateLimited is returned when the key has exhausted its budget.
	// The returned error is a *LimitedError carrying the Retry-After delay.
	ErrRateLimited = errors.New("rate limit exceeded")
	// ErrRateLimitUnavailable is returned when the backend fails and fail_open is false.
	ErrRateLimitUnavailable = errors.New("rate limit backend unavailable")
)

// LimitedError reports a rejected request; errors.Is(err, ErrRateLimited) holds.
type LimitedError struct {
	RetryAfter time.Duration // Time until the next request may pass
}

// Error implements error.
func (e *LimitedError) Error() string { return ErrRateLimited.Error() }

// Unwrap returns ErrRateLimited.
func (e *LimitedError) Unwrap() error { return ErrRateLimited }

// RetryAfterSeconds rounds d up to whole seconds (at least 1), as used in the
// Retry-After header.
func RetryAfterSeconds(d time.Duration) int {
	// Round to the millisecond first so float noise from the backend
	// (10.000001s) does not add a whole second.
	d = d.Round(time.Millisecond)
	if d <= 0 {
		return 1
	}
	return int(math.Ceil(d.Seconds()))
}

// SetRetryAfter sets the Retry-After header (whole seconds, rounded up).
func SetRetryAfter(h http.Header, d time.Duration) {
	h.Set(HeaderRetryAfter, strconv.Itoa(RetryAfterSeconds(d)))
}

// limit is rate requests per period with up to burst at once.
type limit struct {
	period time.Duration
	rate   int
	burst  int
}

// result is the outcome of one check.
type result struct {
	retryAfter time.Duration // > 0 when not allowed
	remaining  int
	allowed    bool
}

// limiterBackend decides whether one more request for key may proceed.
type limiterBackend interface {
	allow(ctx context.Context, key string, l limit) (result, error)
}

// Route identifies the route of a request for per-route limits.
type Route struct {
	ID     string // Route name, e.g. the swagger operationId ("createSignup")
	Method string // HTTP method ("POST")
	Path   string // Path template as in the swagger spec ("/oracle/{id}")
}

// RouteResolver returns the route of a request (false = unknown route).
type RouteResolver func(r *http.Request) (Route, bool)

// RateLimiterOption configures optional RateLimiter dependencies.
type RateLimiterOption func(*RateLimiter)

// WithRouteResolver enables per-route limits (http.rate_limit.routes); without
// it every request uses the default limit.
func WithRouteResolver(fn RouteResolver) RateLimiterOption {
	return func(rl *RateLimiter) { rl.resolveRoute = fn }
}

// routeLimit is a named bucket with its limit.
type routeLimit struct {
	name  string
	limit limit
}

// RateLimiter limits requests per client IP, per optional session id and per
// authenticated user, with per-route budgets, on a memory or Redis backend.
// A disabled RateLimiter (or a nil one) allows everything.
type RateLimiter struct {
	backend        limiterBackend
	ip             *clientip.Resolver
	resolveRoute   RouteResolver
	byMatch        map[string]*routeLimit // "POST /signups"
	byName         map[string]*routeLimit // lowercase route name / operationId
	sessionHeader  string
	sessionCookie  string
	def            routeLimit
	lastFailureLog atomic.Int64
	failOpen       bool
}

// NewRateLimiter builds a RateLimiter from cfg. client is required when
// cfg.Backend is "redis" and ignored otherwise; it may be nil.
func NewRateLimiter(cfg *config.RateLimitConfig, client goredis.UniversalClient,
	opts ...RateLimiterOption,
) (*RateLimiter, error) {
	if cfg == nil || !cfg.Enabled {
		return &RateLimiter{}, nil
	}

	if cfg.RequestsPerSec <= 0 {
		return nil, fmt.Errorf("rate_limit.requests_per_sec must be > 0, got %v", cfg.RequestsPerSec)
	}
	if cfg.Burst <= 0 {
		return nil, fmt.Errorf("rate_limit.burst must be > 0, got %d", cfg.Burst)
	}
	def, err := defaultLimit(cfg.RequestsPerSec, cfg.Burst)
	if err != nil {
		return nil, err
	}

	ip, err := clientip.New(clientip.Config{
		Header:            cfg.ClientIPHeader,
		TrustedProxies:    cfg.TrustedProxies,
		TrustForwardedFor: cfg.TrustForwardedFor,
	})
	if err != nil {
		return nil, fmt.Errorf("rate_limit: %w", err)
	}
	// Since X-Forwarded-For became opt-in, trusted_proxies alone no longer
	// changes the key; fail instead of keying every client on the proxy IP.
	if len(cfg.TrustedProxies) > 0 && strings.TrimSpace(cfg.ClientIPHeader) == "" && !cfg.TrustForwardedFor {
		return nil, errors.New("rate_limit.trusted_proxies is set, but neither client_ip_header nor " +
			"trust_forwarded_for is: every client behind the proxy would share one bucket " +
			"(set trust_forwarded_for: true to read X-Forwarded-For, or client_ip_header)")
	}

	rl := &RateLimiter{
		ip:       ip,
		def:      routeLimit{name: defaultRouteName, limit: def},
		failOpen: cfg.FailOpen,
	}
	if cfg.Session != nil {
		rl.sessionHeader = strings.TrimSpace(cfg.Session.Header)
		rl.sessionCookie = strings.TrimSpace(cfg.Session.Cookie)
	}
	if err := rl.setRoutes(cfg.Routes); err != nil {
		return nil, err
	}
	for _, opt := range opts {
		opt(rl)
	}

	backend, err := newBackend(cfg, client)
	if err != nil {
		return nil, err
	}
	rl.backend = backend

	return rl, nil
}

// newBackend builds the limiter backend selected by cfg.Backend.
func newBackend(cfg *config.RateLimitConfig, client goredis.UniversalClient) (limiterBackend, error) {
	switch cfg.Backend {
	case "", RateLimitBackendMemory:
		idleTTL, err := parseIdleTTL(cfg.IdleTTL)
		if err != nil {
			return nil, err
		}
		return newMemoryLimiter(idleTTL), nil
	case RateLimitBackendRedis:
		if client == nil {
			return nil, errors.New("http.rate_limit.backend=redis requires the redis module (set redis.enabled=true)")
		}
		prefix := defaultRedisKeyPrefix
		if cfg.Redis != nil && cfg.Redis.KeyPrefix != "" {
			prefix = cfg.Redis.KeyPrefix
		}
		return newRedisLimiter(client, prefix), nil
	default:
		return nil, fmt.Errorf("rate_limit.backend must be %q or %q, got %q",
			RateLimitBackendMemory, RateLimitBackendRedis, cfg.Backend)
	}
}

// defaultLimit expresses requests_per_sec/burst as rate per period.
func defaultLimit(requestsPerSec float64, burst int) (limit, error) {
	// One request per emission interval; this also supports fractional rates.
	period := time.Duration(float64(time.Second) / requestsPerSec)
	if period <= 0 {
		return limit{}, fmt.Errorf("rate_limit.requests_per_sec too large: %v", requestsPerSec)
	}
	return limit{rate: 1, period: period, burst: burst}, nil
}

// setRoutes validates and indexes http.rate_limit.routes. Entries with rate 0
// are placeholders (registered defaults) and fall back to the default limit.
func (rl *RateLimiter) setRoutes(routes map[string]*config.RateLimitRouteConfig) error {
	rl.byMatch = make(map[string]*routeLimit)
	rl.byName = make(map[string]*routeLimit)

	for name, rc := range routes {
		if rc == nil || rc.Rate == 0 {
			continue
		}
		key := "rate_limit.routes." + name
		if rc.Rate < 0 || rc.Burst < 0 {
			return fmt.Errorf("%s: rate and burst must be >= 0", key)
		}
		if strings.ContainsAny(name, " :") || strings.EqualFold(name, defaultRouteName) {
			return fmt.Errorf("%s: invalid route name", key)
		}
		period := defaultRoutePeriod
		if rc.Period != "" {
			d, err := time.ParseDuration(rc.Period)
			if err != nil || d <= 0 {
				return fmt.Errorf("%s.period must be a positive duration, got %q", key, rc.Period)
			}
			period = d
		}
		burst := rc.Burst
		if burst == 0 {
			burst = rc.Rate
		}

		lowerName := strings.ToLower(name)
		route := &routeLimit{name: lowerName, limit: limit{rate: rc.Rate, period: period, burst: burst}}
		if rc.Match == "" {
			rl.byName[lowerName] = route
			continue
		}
		match, err := parseMatch(rc.Match)
		if err != nil {
			return fmt.Errorf("%s.match: %w", key, err)
		}
		if _, dup := rl.byMatch[match]; dup {
			return fmt.Errorf("%s.match: %q is used by another route", key, rc.Match)
		}
		rl.byMatch[match] = route
	}
	return nil
}

// parseMatch normalises "post  /signups" to "POST /signups".
func parseMatch(s string) (string, error) {
	fields := strings.Fields(s)
	if len(fields) != 2 || !strings.HasPrefix(fields[1], "/") {
		return "", fmt.Errorf("want \"METHOD /path/template\", got %q", s)
	}
	return strings.ToUpper(fields[0]) + " " + fields[1], nil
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

// Middleware returns a middleware that limits requests per client IP and,
// when the request carries a session id (http.rate_limit.session), per
// session too; both limits must allow the request.
//
// Each route uses its own budget (http.rate_limit.routes) or the shared
// default. The client IP comes from the TCP peer, or from the configured
// client IP header when the peer is a trusted proxy (see package clientip).
// Requests to exemptPaths (e.g. health checks) are never limited. Over-limit
// requests get 429 with Retry-After; backend failures get 503 unless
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

			route := rl.routeFor(r)
			keys := []string{"ip:" + route.name + ":" + rl.ip.ClientIP(r)}
			if sid := rl.sessionID(r); sid != "" {
				keys = append(keys, "sid:"+route.name+":"+sid)
			}

			res, err := rl.allowKeys(r.Context(), route.limit, keys...)
			if err != nil {
				writeJSONError(w, http.StatusServiceUnavailable, "rate limit backend unavailable")
				return
			}
			if res != nil {
				h := w.Header()
				h.Set(HeaderRateLimitLimit, strconv.Itoa(route.limit.burst))
				h.Set(HeaderRateLimitRemaining, strconv.Itoa(res.remaining))
				if !res.allowed {
					SetRetryAfter(h, res.retryAfter)
					writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// AllowUser applies the route's limit to an authenticated user ID. It returns
// nil, a *LimitedError (errors.Is ErrRateLimited) or an error wrapping
// ErrRateLimitUnavailable.
func (rl *RateLimiter) AllowUser(r *http.Request, userID string) error {
	if userID == "" || !rl.Enabled() {
		return nil
	}
	route := rl.routeFor(r)
	return rl.check(r.Context(), route.limit, "user:"+route.name+":"+userID)
}

// routeFor returns the bucket of the request's route.
func (rl *RateLimiter) routeFor(r *http.Request) *routeLimit {
	if rl.resolveRoute == nil || (len(rl.byMatch) == 0 && len(rl.byName) == 0) {
		return &rl.def
	}
	route, ok := rl.resolveRoute(r)
	if !ok {
		return &rl.def
	}
	if rt, ok := rl.byMatch[strings.ToUpper(route.Method)+" "+route.Path]; ok {
		return rt
	}
	if rt, ok := rl.byName[strings.ToLower(route.ID)]; ok {
		return rt
	}
	return &rl.def
}

// sessionID returns a fixed-length digest of the request's session id ("" if
// none). Hashing bounds the key size whatever the client sends.
func (rl *RateLimiter) sessionID(r *http.Request) string {
	var value string
	if rl.sessionHeader != "" {
		value = strings.TrimSpace(r.Header.Get(rl.sessionHeader))
	}
	if value == "" && rl.sessionCookie != "" {
		if c, err := r.Cookie(rl.sessionCookie); err == nil {
			value = strings.TrimSpace(c.Value)
		}
	}
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:16])
}

// allowKeys checks every key against the backend (all must allow) and applies
// the fail-open policy. The result merges the keys (fewest remaining, longest
// Retry-After); it is nil when no backend answered (fail open). The error is
// non-nil only when the backend failed and fail_open is false.
func (rl *RateLimiter) allowKeys(ctx context.Context, l limit, keys ...string) (*result, error) {
	var merged *result
	for _, key := range keys {
		res, err := rl.backend.allow(ctx, key, l)
		if err != nil {
			if rl.failOpen {
				rl.logFailure(ctx, "rate limit backend error, allowing request (fail_open): %v", err)
				continue
			}
			rl.logFailure(ctx, "rate limit backend error, rejecting request: %v", err)
			return nil, fmt.Errorf("%w: %w", ErrRateLimitUnavailable, err)
		}
		if merged == nil {
			merged = &res
		} else {
			merged.allowed = merged.allowed && res.allowed
			merged.remaining = min(merged.remaining, res.remaining)
			merged.retryAfter = max(merged.retryAfter, res.retryAfter)
		}
		if !merged.allowed {
			// One rejecting key is enough; don't spend the others' budget.
			break
		}
	}
	return merged, nil
}

// check runs allowKeys and turns a rejection into a *LimitedError.
func (rl *RateLimiter) check(ctx context.Context, l limit, keys ...string) error {
	res, err := rl.allowKeys(ctx, l, keys...)
	if err != nil {
		return err
	}
	if res != nil && !res.allowed {
		return &LimitedError{RetryAfter: res.retryAfter}
	}
	return nil
}

// allow checks a single key with the default limit (tests).
func (rl *RateLimiter) allow(ctx context.Context, key string) error {
	if !rl.Enabled() {
		return nil
	}
	return rl.check(ctx, rl.def.limit, key)
}

// logFailure logs at most once per backendFailureLogInterval to avoid
// flooding the log while the backend is down. The entry carries the request
// context (trace/request ids) but never the rate limit key, which holds the
// client IP or a session hash.
func (rl *RateLimiter) logFailure(ctx context.Context, format string, err error) {
	now := time.Now().UnixNano()
	last := rl.lastFailureLog.Load()
	if now-last < int64(backendFailureLogInterval) || !rl.lastFailureLog.CompareAndSwap(last, now) {
		return
	}
	logger.FromContext(ctx).Warnf(format, err)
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
