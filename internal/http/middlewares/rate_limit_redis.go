package middlewares

import (
	"context"
	"fmt"
	"strconv"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// redisRateLimitTimeout bounds each limiter call so a slow Redis cannot stall
// requests for the full client read timeout.
const redisRateLimitTimeout = 500 * time.Millisecond

// gcraScript is a generic cell rate algorithm (GCRA) check in one atomic call.
// The key stores the theoretical arrival time (TAT) of the next request, in
// seconds since a fixed epoch (kept small so doubles stay precise to the
// microsecond), and expires when the bucket would be full again.
//
// KEYS[1] = key, ARGV[1] = burst, ARGV[2] = emission interval in seconds.
// Returns {allowed (0/1), remaining, retry_after_seconds (string)}.
var gcraScript = goredis.NewScript(`
redis.replicate_commands()
local burst = tonumber(ARGV[1])
local emission = tonumber(ARGV[2])
local t = redis.call("TIME")
local now = (tonumber(t[1]) - 1700000000) + tonumber(t[2]) / 1000000
local tat = tonumber(redis.call("GET", KEYS[1]) or now) or now
if tat < now then
  tat = now
end
-- wait > 0: seconds until the request would conform (1us tolerance for float noise)
local wait = (tat - now) - emission * (burst - 1)
if wait > 0.000001 then
  return {0, 0, tostring(wait)}
end
local new_tat = tat + emission
redis.call("SET", KEYS[1], tostring(new_tat), "EX", math.ceil(new_tat - now))
return {1, math.floor(-wait / emission + 0.000001), "0"}
`)

// redisLimiter is a distributed limiter (GCRA in a Lua script): one atomic
// call per check, keys expire on their own.
type redisLimiter struct {
	client goredis.UniversalClient
	prefix string
}

func newRedisLimiter(client goredis.UniversalClient, prefix string) *redisLimiter {
	return &redisLimiter{client: client, prefix: prefix}
}

// allow implements limiterBackend. The token bucket's rate/burst map to GCRA
// as emission interval = period/rate and delay tolerance = burst intervals.
func (rl *redisLimiter) allow(ctx context.Context, key string, l limit) (result, error) {
	ctx, cancel := context.WithTimeout(ctx, redisRateLimitTimeout)
	defer cancel()

	emission := l.period.Seconds() / float64(l.rate)
	v, err := gcraScript.Run(ctx, rl.client, []string{rl.prefix + key},
		l.burst, strconv.FormatFloat(emission, 'f', -1, 64)).Slice()
	if err != nil {
		return result{}, fmt.Errorf("redis rate limit: %w", err)
	}
	return parseGCRAResult(v)
}

func parseGCRAResult(v []any) (result, error) {
	if len(v) != 3 {
		return result{}, fmt.Errorf("redis rate limit: unexpected reply %v", v)
	}
	allowed, ok1 := v[0].(int64)
	remaining, ok2 := v[1].(int64)
	retryStr, ok3 := v[2].(string)
	if !ok1 || !ok2 || !ok3 {
		return result{}, fmt.Errorf("redis rate limit: unexpected reply %v", v)
	}
	retry, err := strconv.ParseFloat(retryStr, 64)
	if err != nil {
		return result{}, fmt.Errorf("redis rate limit: bad retry_after %q: %w", retryStr, err)
	}
	return result{
		allowed:    allowed == 1,
		remaining:  int(remaining),
		retryAfter: time.Duration(retry * float64(time.Second)),
	}, nil
}
