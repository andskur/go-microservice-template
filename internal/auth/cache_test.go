package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// fakeValidator counts calls and returns a configured result per token.
type fakeValidator struct {
	results map[string]*Principal
	err     error
	calls   map[string]int
	mu      sync.Mutex
}

func newFakeValidator() *fakeValidator {
	return &fakeValidator{results: map[string]*Principal{}, calls: map[string]int{}}
}

func (f *fakeValidator) Validate(_ context.Context, token string) (*Principal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[token]++
	if f.err != nil {
		return nil, f.err
	}
	if p, ok := f.results[token]; ok {
		return p, nil
	}
	return nil, ErrUnauthenticated
}

func (f *fakeValidator) count(token string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[token]
}

// fakeClock is a manually advanced clock.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func newCached(t *testing.T, next Validator, ttl time.Duration, size int) (*CachedValidator, *fakeClock) {
	t.Helper()
	v, ok := NewCachedValidator(next, ttl, size).(*CachedValidator)
	if !ok {
		t.Fatal("expected a *CachedValidator")
	}
	clock := &fakeClock{now: time.Unix(1_700_000_000, 0)}
	v.now = clock.Now
	return v, clock
}

func TestNewCachedValidator_Disabled(t *testing.T) {
	next := newFakeValidator()
	for _, tc := range []struct {
		name string
		ttl  time.Duration
		size int
	}{
		{"zero ttl", 0, 10},
		{"negative ttl", -time.Second, 10},
		{"zero size", time.Second, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if v := NewCachedValidator(next, tc.ttl, tc.size); v != Validator(next) {
				t.Fatalf("expected the underlying validator, got %T", v)
			}
		})
	}
}

func TestCachedValidator_HitAndExpiry(t *testing.T) {
	ctx := context.Background()
	next := newFakeValidator()
	next.results["tok"] = &Principal{UserID: "u1"}
	cache, clock := newCached(t, next, 5*time.Second, 10)

	for i := 0; i < 3; i++ {
		p, err := cache.Validate(ctx, "tok")
		if err != nil || p.UserID != "u1" {
			t.Fatalf("Validate #%d: %v, %v", i, p, err)
		}
	}
	if got := next.count("tok"); got != 1 {
		t.Fatalf("validator calls = %d, want 1 (cache hits)", got)
	}

	clock.Advance(5 * time.Second)
	if _, err := cache.Validate(ctx, "tok"); err != nil {
		t.Fatal(err)
	}
	if got := next.count("tok"); got != 2 {
		t.Fatalf("validator calls after ttl = %d, want 2", got)
	}
}

func TestCachedValidator_RespectsTokenExpiry(t *testing.T) {
	ctx := context.Background()
	next := newFakeValidator()
	cache, clock := newCached(t, next, time.Minute, 10)
	next.results["short"] = &Principal{UserID: "u1", ExpiresAt: clock.now.Add(2 * time.Second)}

	if _, err := cache.Validate(ctx, "short"); err != nil {
		t.Fatal(err)
	}
	clock.Advance(1 * time.Second)
	if _, err := cache.Validate(ctx, "short"); err != nil {
		t.Fatal(err)
	}
	if got := next.count("short"); got != 1 {
		t.Fatalf("calls before token expiry = %d, want 1", got)
	}

	// Token expired before the cache ttl: the entry is gone, and the (stale)
	// validator answer is rejected as expired.
	clock.Advance(1 * time.Second)
	_, err := cache.Validate(ctx, "short")
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected ErrUnauthenticated for expired token, got %v", err)
	}
	if got := next.count("short"); got != 2 {
		t.Fatalf("calls after token expiry = %d, want 2", got)
	}
	if cache.Len() != 0 {
		t.Fatalf("expired principal must not be cached, len = %d", cache.Len())
	}
}

func TestCachedValidator_FailuresNotCached(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		err  error
		name string
	}{
		{name: "unauthenticated", err: ErrUnauthenticated},
		{name: "unavailable", err: ErrUnavailable},
		{name: "internal", err: errors.New("boom")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := newFakeValidator()
			next.err = tc.err
			cache, _ := newCached(t, next, time.Minute, 10)

			for i := 0; i < 2; i++ {
				if _, err := cache.Validate(ctx, "tok"); !errors.Is(err, tc.err) {
					t.Fatalf("got %v, want %v", err, tc.err)
				}
			}
			if got := next.count("tok"); got != 2 {
				t.Fatalf("calls = %d, want 2 (no negative caching)", got)
			}
		})
	}
}

func TestCachedValidator_BoundedLRU(t *testing.T) {
	ctx := context.Background()
	next := newFakeValidator()
	for _, tok := range []string{"a", "b", "c"} {
		next.results[tok] = &Principal{UserID: tok}
	}
	cache, _ := newCached(t, next, time.Minute, 2)

	mustValidate := func(tok string) {
		t.Helper()
		if _, err := cache.Validate(ctx, tok); err != nil {
			t.Fatal(err)
		}
	}

	mustValidate("a")
	mustValidate("b")
	mustValidate("a") // a is now most recently used
	mustValidate("c") // evicts b

	if cache.Len() != 2 {
		t.Fatalf("len = %d, want 2", cache.Len())
	}

	mustValidate("a")
	mustValidate("b")
	if next.count("a") != 1 {
		t.Errorf("a was evicted (calls %d), want cached", next.count("a"))
	}
	if next.count("b") != 2 {
		t.Errorf("b calls = %d, want 2 (evicted as least recently used)", next.count("b"))
	}
}

func TestPrincipal_HasRole(t *testing.T) {
	p := &Principal{Roles: []string{"admin", "reader"}}
	if !p.HasRole("admin") || p.HasRole("writer") {
		t.Fatal("HasRole mismatch")
	}
	var nilP *Principal
	if nilP.HasRole("admin") {
		t.Fatal("nil principal has no roles")
	}
}

func TestContext(t *testing.T) {
	ctx := context.Background()
	if FromContext(ctx) != nil {
		t.Fatal("expected no principal")
	}
	p := &Principal{UserID: "u1"}
	if got := FromContext(WithPrincipal(ctx, p)); got != p {
		t.Fatalf("got %v, want %v", got, p)
	}
}
