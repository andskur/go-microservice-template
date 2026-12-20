// Package reporter defines the error reporting abstraction used by the
// transports (HTTP/gRPC recovery) and the module manager.
//
// Components depend on the ErrorReporter interface only; the concrete
// implementation (e.g. the Sentry module) is injected by the application.
// When reporting is disabled a no-op implementation is used, so callers never
// need nil checks.
package reporter

import (
	"context"
	"maps"
	"sync"
)

// ErrorReporter reports errors and recovered panics to an external error
// tracking service.
//
// Error messages and panic strings are sent as they are. They must not contain
// personal data or user input (emails, names, free text, tokens): wrap with
// IDs only, e.g. fmt.Errorf("get user %s: %w", userID, err), never with the
// email or the request payload.
type ErrorReporter interface {
	// CaptureException reports an error; its message is sent as is. A nil
	// error is ignored.
	CaptureException(ctx context.Context, err error)
	// Recover reports a value recovered from a panic. Errors and strings are
	// sent as they are; other values are reported by their type only.
	Recover(ctx context.Context, recovered any)
}

// Nop is an ErrorReporter that discards everything.
type Nop struct{}

// CaptureException implements ErrorReporter.
func (Nop) CaptureException(context.Context, error) {}

// Recover implements ErrorReporter.
func (Nop) Recover(context.Context, any) {}

// OrNop returns r, or a Nop reporter when r is nil.
func OrNop(r ErrorReporter) ErrorReporter {
	if r == nil {
		return Nop{}
	}
	return r
}

// scopeKey is the context key of the per-request Scope.
type scopeKey struct{}

// Scope carries per-request context for reported events. It is mutable so
// that inner layers (e.g. authentication) can enrich it after an outer layer
// (e.g. the recovery middleware) has created it; the outer layer then reports
// with the enriched data.
type Scope struct {
	tags   map[string]string
	userID string
	mu     sync.Mutex
}

// WithScope returns a context carrying a new, empty Scope.
func WithScope(ctx context.Context) context.Context {
	return context.WithValue(ctx, scopeKey{}, &Scope{tags: map[string]string{}})
}

// ScopeFrom returns the Scope stored in ctx, or nil.
func ScopeFrom(ctx context.Context) *Scope {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(scopeKey{}).(*Scope)
	return s
}

// SetUserID records the authenticated user's ID in the request scope (no-op
// without a scope). Only an opaque ID is kept; never pass emails or names.
func SetUserID(ctx context.Context, id string) {
	if s := ScopeFrom(ctx); s != nil {
		s.mu.Lock()
		s.userID = id
		s.mu.Unlock()
	}
}

// SetTag records a tag in the request scope (no-op without a scope).
func SetTag(ctx context.Context, key, value string) {
	if s := ScopeFrom(ctx); s != nil {
		s.mu.Lock()
		s.tags[key] = value
		s.mu.Unlock()
	}
}

// UserID returns the user ID recorded in the scope ("" when unset or nil).
func (s *Scope) UserID() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.userID
}

// Tags returns a copy of the tags recorded in the scope (nil for a nil scope).
func (s *Scope) Tags() map[string]string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.tags)
}
