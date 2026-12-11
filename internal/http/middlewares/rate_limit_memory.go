package middlewares

import (
	"context"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type limiterEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// memoryLimiter keeps one token bucket per key in process memory.
// Limiters idle for longer than idleTTL are evicted once their bucket is full
// again, so eviction never resets a limit (e.g. a route with period 1h).
type memoryLimiter struct {
	now       func() time.Time
	clients   map[string]*limiterEntry
	lastSweep time.Time
	idleTTL   time.Duration
	mu        sync.Mutex
}

func newMemoryLimiter(idleTTL time.Duration) *memoryLimiter {
	return &memoryLimiter{
		now:     time.Now,
		clients: make(map[string]*limiterEntry),
		idleTTL: idleTTL,
	}
}

// allow implements limiterBackend; the memory backend never fails. A key's
// bucket is created with l on first use (keys include the route, so a key
// always has the same limit).
func (ml *memoryLimiter) allow(_ context.Context, key string, l limit) (result, error) {
	ml.mu.Lock()
	defer ml.mu.Unlock()

	now := ml.now()
	ml.sweepLocked(now)

	e, ok := ml.clients[key]
	if !ok {
		perSec := rate.Limit(float64(l.rate) / l.period.Seconds())
		e = &limiterEntry{limiter: rate.NewLimiter(perSec, l.burst)}
		ml.clients[key] = e
	}
	e.lastSeen = now

	r := e.limiter.ReserveN(now, 1)
	if !r.OK() {
		return result{retryAfter: l.period}, nil
	}
	if delay := r.DelayFrom(now); delay > 0 {
		r.CancelAt(now)
		return result{retryAfter: delay}, nil
	}
	return result{allowed: true, remaining: int(e.limiter.TokensAt(now))}, nil
}

// sweepLocked evicts idle limiters at most once per idleTTL/2. A limiter is
// evicted only when its bucket has refilled to the burst: a full bucket is the
// same as a new one, so a client cannot get a fresh bucket by waiting idle_ttl
// when the refill takes longer (period > idle_ttl).
func (ml *memoryLimiter) sweepLocked(now time.Time) {
	if now.Sub(ml.lastSweep) < ml.idleTTL/2 {
		return
	}
	ml.lastSweep = now
	for key, e := range ml.clients {
		if now.Sub(e.lastSeen) > ml.idleTTL && e.limiter.TokensAt(now) >= float64(e.limiter.Burst()) {
			delete(ml.clients, key)
		}
	}
}

// size returns the number of tracked keys (for tests).
func (ml *memoryLimiter) size() int {
	ml.mu.Lock()
	defer ml.mu.Unlock()
	return len(ml.clients)
}
