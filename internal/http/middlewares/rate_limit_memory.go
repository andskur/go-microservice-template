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
// Limiters idle for longer than idleTTL are evicted.
type memoryLimiter struct {
	now       func() time.Time
	clients   map[string]*limiterEntry
	lastSweep time.Time
	limit     rate.Limit
	burst     int
	idleTTL   time.Duration
	mu        sync.Mutex
}

func newMemoryLimiter(requestsPerSec float64, burst int, idleTTL time.Duration) *memoryLimiter {
	return &memoryLimiter{
		now:     time.Now,
		clients: make(map[string]*limiterEntry),
		limit:   rate.Limit(requestsPerSec),
		burst:   burst,
		idleTTL: idleTTL,
	}
}

// allow implements limiterBackend; the memory backend never fails.
func (ml *memoryLimiter) allow(_ context.Context, key string) (bool, error) {
	return ml.allowKey(key), nil
}

// allowKey reports whether a request for key may proceed.
func (ml *memoryLimiter) allowKey(key string) bool {
	ml.mu.Lock()
	defer ml.mu.Unlock()

	now := ml.now()
	ml.sweepLocked(now)

	e, ok := ml.clients[key]
	if !ok {
		e = &limiterEntry{limiter: rate.NewLimiter(ml.limit, ml.burst)}
		ml.clients[key] = e
	}
	e.lastSeen = now

	return e.limiter.AllowN(now, 1)
}

// sweepLocked evicts idle limiters at most once per idleTTL/2.
func (ml *memoryLimiter) sweepLocked(now time.Time) {
	if now.Sub(ml.lastSweep) < ml.idleTTL/2 {
		return
	}
	ml.lastSweep = now
	for key, e := range ml.clients {
		if now.Sub(e.lastSeen) > ml.idleTTL {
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
