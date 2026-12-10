package middlewares

import (
	"context"
	"fmt"
	"time"

	"github.com/go-redis/redis_rate/v10"
	goredis "github.com/redis/go-redis/v9"
)

const (
	// redisRateLimitTimeout bounds each limiter call so a slow Redis cannot
	// stall requests for the full client read timeout.
	redisRateLimitTimeout = 500 * time.Millisecond
	// redisRateLimitPrefix namespaces keys (redis_rate adds its own "rate:").
	redisRateLimitPrefix = "http:"
)

// redisLimiter is a distributed limiter (GCRA via go-redis/redis_rate): one
// atomic Lua script call per request, keys expire on their own.
type redisLimiter struct {
	limiter *redis_rate.Limiter
	limit   redis_rate.Limit
}

// newRedisLimiter converts requests_per_sec/burst to a GCRA limit with the
// same semantics as the token bucket: a sustained rate of requestsPerSec and
// up to burst requests at once.
func newRedisLimiter(client goredis.UniversalClient, requestsPerSec float64, burst int) (*redisLimiter, error) {
	// One request per emission interval; this also supports fractional rates.
	period := time.Duration(float64(time.Second) / requestsPerSec)
	if period <= 0 {
		return nil, fmt.Errorf("rate_limit.requests_per_sec too large for the redis backend: %v", requestsPerSec)
	}

	return &redisLimiter{
		limiter: redis_rate.NewLimiter(client),
		limit:   redis_rate.Limit{Rate: 1, Period: period, Burst: burst},
	}, nil
}

// allow implements limiterBackend.
func (rl *redisLimiter) allow(ctx context.Context, key string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, redisRateLimitTimeout)
	defer cancel()

	res, err := rl.limiter.Allow(ctx, redisRateLimitPrefix+key, rl.limit)
	if err != nil {
		return false, fmt.Errorf("redis rate limit: %w", err)
	}
	return res.Allowed > 0, nil
}
