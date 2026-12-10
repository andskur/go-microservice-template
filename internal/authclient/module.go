// Package authclient implements the auth service client module: it validates
// bearer tokens via the AuthService.ValidateToken RPC (api/proto/authservice)
// and caches successful results briefly. It implements auth.Validator and is
// shared by every transport that authenticates callers (HTTP, WebSocket).
package authclient

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/status"

	"microservice-template/api/proto/authservice"
	"microservice-template/config"
	"microservice-template/internal/auth"
	"microservice-template/internal/grpcclient"
	"microservice-template/pkg/logger"
)

// ErrNotReady is returned before Init or after Stop.
var ErrNotReady = errors.New("auth client not initialized")

// Module owns the connection to the auth service and implements
// module.Module and auth.Validator.
type Module struct {
	config    *config.AuthServiceConfig
	conn      *grpc.ClientConn
	validator auth.Validator
	mu        sync.RWMutex
}

// NewModule creates the auth client module.
func NewModule(cfg *config.AuthServiceConfig) *Module {
	return &Module{config: cfg}
}

// Name returns the module identifier.
func (m *Module) Name() string {
	return "auth-client"
}

// Init validates the config and creates the connection (lazy, no network
// I/O) through grpcclient.Dial, so TLS/mTLS and timeouts work as for every
// other gRPC client. Idempotent.
func (m *Module) Init(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.conn != nil {
		return nil
	}

	logger.Log().Infof("initializing %s module", m.Name())

	if m.config == nil {
		return errors.New("auth service config is nil")
	}

	ttl, err := parseCacheTTL(m.config.CacheTTL)
	if err != nil {
		return err
	}
	if m.config.CacheSize < 0 {
		return fmt.Errorf("cache_size must not be negative, got %d", m.config.CacheSize)
	}

	conn, err := grpcclient.Dial(&config.GRPCClientConfig{
		Address: m.config.Address,
		Timeout: m.config.Timeout,
		TLS:     m.config.TLS,
	})
	if err != nil {
		return fmt.Errorf("%s: %w", m.Name(), err)
	}

	m.conn = conn
	m.validator = auth.NewCachedValidator(
		&rpcValidator{client: authservice.NewAuthServiceClient(conn)}, ttl, m.config.CacheSize)

	logger.Log().Infof("%s module initialized (address: %s, cache ttl: %s, cache size: %d)",
		m.Name(), m.config.Address, ttl, m.config.CacheSize)
	return nil
}

// Start begins connecting in the background; it never blocks or fails on an
// unreachable auth service (requests then fail with 503).
func (m *Module) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.conn == nil {
		return ErrNotReady
	}

	logger.Log().Infof("starting %s module", m.Name())
	m.conn.Connect()
	return nil
}

// Stop closes the connection. Idempotent.
func (m *Module) Stop(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.conn == nil {
		return nil
	}

	logger.Log().Infof("stopping %s module", m.Name())

	err := m.conn.Close()
	m.conn, m.validator = nil, nil
	if err != nil {
		return fmt.Errorf("close %s connection: %w", m.Name(), err)
	}
	return nil
}

// HealthCheck reports whether the connection exists and is not shut down.
// Like named gRPC clients it does not fail while the auth service is
// unreachable: that surfaces as 503 on authenticated requests instead of
// marking the whole service unready.
func (m *Module) HealthCheck(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.conn == nil {
		return ErrNotReady
	}
	if state := m.conn.GetState(); state == connectivity.Shutdown {
		return fmt.Errorf("connection to %s is %s", m.config.Address, state)
	}
	return nil
}

// Validate implements auth.Validator (cached).
func (m *Module) Validate(ctx context.Context, token string) (*auth.Principal, error) {
	m.mu.RLock()
	v := m.validator
	m.mu.RUnlock()

	if v == nil {
		return nil, fmt.Errorf("%w: %w", auth.ErrUnavailable, ErrNotReady)
	}
	return v.Validate(ctx, token)
}

// parseCacheTTL parses cache_ttl; empty or "0s" disables the cache.
func parseCacheTTL(value string) (time.Duration, error) {
	if value == "" {
		return 0, nil
	}
	ttl, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("parse cache_ttl: %w", err)
	}
	if ttl < 0 {
		return 0, fmt.Errorf("cache_ttl must not be negative, got %q", value)
	}
	return ttl, nil
}

// rpcValidator calls AuthService.ValidateToken and maps the result.
type rpcValidator struct {
	client authservice.AuthServiceClient
}

func (v *rpcValidator) Validate(ctx context.Context, token string) (*auth.Principal, error) {
	if token == "" {
		return nil, fmt.Errorf("%w: empty token", auth.ErrUnauthenticated)
	}

	resp, err := v.client.ValidateToken(ctx, &authservice.ValidateTokenRequest{Token: token})
	if err != nil {
		return nil, mapError(err)
	}

	if resp.GetUserId() == "" {
		return nil, errors.New("validate token: auth service returned an empty user_id")
	}

	p := &auth.Principal{
		UserID: resp.GetUserId(),
		Email:  resp.GetEmail(),
		Roles:  resp.GetRoles(),
		Claims: resp.GetClaims(),
	}
	if exp := resp.GetExpiresAt(); exp > 0 {
		p.ExpiresAt = time.Unix(exp, 0)
	}
	return p, nil
}

// mapError maps gRPC errors to auth.ErrUnauthenticated / auth.ErrUnavailable;
// anything else is returned as an internal error.
func mapError(err error) error {
	switch status.Code(err) { //nolint:exhaustive // all other codes are internal errors
	case codes.Unauthenticated, codes.InvalidArgument, codes.PermissionDenied:
		return fmt.Errorf("%w: %s", auth.ErrUnauthenticated, status.Convert(err).Message())
	case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled, codes.ResourceExhausted:
		return fmt.Errorf("%w: %w", auth.ErrUnavailable, err)
	default:
		return fmt.Errorf("validate token: %w", err)
	}
}
