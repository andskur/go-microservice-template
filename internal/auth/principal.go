// Package auth holds the transport-neutral authentication primitives shared by
// the HTTP, gRPC and WebSocket transports: the authenticated Principal, the
// Validator interface implemented by the auth service client, a token cache,
// and propagation of the principal in gRPC metadata.
package auth

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrUnauthenticated means the token is missing, invalid, expired or revoked (HTTP 401).
	ErrUnauthenticated = errors.New("unauthenticated")
	// ErrUnavailable means the token could not be validated right now,
	// e.g. the auth service is down or timed out (HTTP 503).
	ErrUnavailable = errors.New("auth service unavailable")
)

// Principal is the authenticated caller.
type Principal struct {
	ExpiresAt time.Time         // Token expiry (zero = unknown)
	Claims    map[string]string // Additional claims (e.g. "name", "tenant")
	UserID    string            // Subject, e.g. the user UUID
	Email     string            // Email address, if known
	Roles     []string          // Roles / scopes
}

// HasRole reports whether the principal has the given role.
func (p *Principal) HasRole(role string) bool {
	if p == nil {
		return false
	}
	for _, r := range p.Roles {
		if r == role {
			return true
		}
	}
	return false
}

// Validator validates a raw token (without the "Bearer " prefix) and returns
// the principal. Errors wrap ErrUnauthenticated or ErrUnavailable; any other
// error is an internal failure.
type Validator interface {
	Validate(ctx context.Context, token string) (*Principal, error)
}

type principalKey struct{}

// WithPrincipal returns a copy of ctx carrying p.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// FromContext returns the principal stored in ctx, or nil.
func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalKey{}).(*Principal)
	return p
}
