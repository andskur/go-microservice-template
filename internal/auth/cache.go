package auth

import (
	"container/list"
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"time"
)

// CachedValidator caches successful validations of an underlying Validator
// for a short TTL, so a burst of requests with the same token costs one RPC
// while revocation still takes effect within the TTL.
//
//   - Keys are SHA-256 hashes of the token; raw tokens are never stored.
//   - Only successful results are cached; failures always reach the validator.
//   - An entry expires at min(now+ttl, principal.ExpiresAt).
//   - The cache holds at most size entries (least recently used are evicted).
type CachedValidator struct {
	next    Validator
	now     func() time.Time
	entries map[[sha256.Size]byte]*list.Element
	lru     *list.List // front = most recently used
	ttl     time.Duration
	size    int
	mu      sync.Mutex
}

type cacheEntry struct {
	expires   time.Time
	principal *Principal
	key       [sha256.Size]byte
}

// NewCachedValidator wraps next with a cache. ttl <= 0 or size <= 0 disables
// caching and returns next itself.
func NewCachedValidator(next Validator, ttl time.Duration, size int) Validator {
	if ttl <= 0 || size <= 0 {
		return next
	}
	return &CachedValidator{
		next:    next,
		now:     time.Now,
		ttl:     ttl,
		size:    size,
		entries: make(map[[sha256.Size]byte]*list.Element, size),
		lru:     list.New(),
	}
}

// Validate returns the cached principal for token or asks the underlying validator.
func (c *CachedValidator) Validate(ctx context.Context, token string) (*Principal, error) {
	key := sha256.Sum256([]byte(token))

	if p := c.get(key); p != nil {
		return p, nil
	}

	p, err := c.next.Validate(ctx, token)
	if err != nil {
		return nil, err
	}

	now := c.now()
	if !p.ExpiresAt.IsZero() && !p.ExpiresAt.After(now) {
		return nil, fmt.Errorf("%w: token expired", ErrUnauthenticated)
	}

	expires := now.Add(c.ttl)
	if !p.ExpiresAt.IsZero() && p.ExpiresAt.Before(expires) {
		expires = p.ExpiresAt
	}
	c.put(key, p, expires)

	return p, nil
}

// Len returns the number of cached entries (including expired, not yet evicted ones).
func (c *CachedValidator) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lru.Len()
}

func (c *CachedValidator) get(key [sha256.Size]byte) *Principal {
	c.mu.Lock()
	defer c.mu.Unlock()

	elem, ok := c.entries[key]
	if !ok {
		return nil
	}

	entry, _ := elem.Value.(*cacheEntry)
	if !c.now().Before(entry.expires) {
		c.remove(elem)
		return nil
	}

	c.lru.MoveToFront(elem)
	return entry.principal
}

func (c *CachedValidator) put(key [sha256.Size]byte, p *Principal, expires time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if elem, ok := c.entries[key]; ok {
		entry, _ := elem.Value.(*cacheEntry)
		entry.principal, entry.expires = p, expires
		c.lru.MoveToFront(elem)
		return
	}

	for c.lru.Len() >= c.size {
		c.remove(c.lru.Back())
	}

	c.entries[key] = c.lru.PushFront(&cacheEntry{key: key, principal: p, expires: expires})
}

func (c *CachedValidator) remove(elem *list.Element) {
	entry, _ := c.lru.Remove(elem).(*cacheEntry)
	delete(c.entries, entry.key)
}
