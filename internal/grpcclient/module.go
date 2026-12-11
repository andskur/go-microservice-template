// Package grpcclient provides named gRPC client connections to peer services.
//
// Each client configured under `grpc_clients.<name>` becomes one Module (one
// connection, its own lifecycle and health check in the module manager). The
// modules are grouped in Clients, from which callers get a typed client by
// name, e.g. Client(clients, "waitlist", waitlistv1.NewWaitlistServiceClient).
package grpcclient

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/stats"

	"microservice-template/config"
	"microservice-template/internal/tracing"
	"microservice-template/pkg/logger"
)

// ModuleNamePrefix prefixes the module name of every named client, so the
// module manager and the health endpoint report e.g. "grpc-client:waitlist".
const ModuleNamePrefix = "grpc-client:"

// ErrNotInitialized is returned when a client is used before Init or after Stop.
var ErrNotInitialized = errors.New("grpc client not initialized")

// Module implements module.Module for one named gRPC client connection.
type Module struct {
	config       *config.GRPCClientConfig
	conn         *grpc.ClientConn
	statsHandler stats.Handler // nil unless tracing is enabled
	name         string
	mu           sync.RWMutex
}

// NewModule creates the module for the client called name.
func NewModule(name string, cfg *config.GRPCClientConfig) *Module {
	return &Module{
		name:   name,
		config: cfg,
	}
}

// SetTracing enables OpenTelemetry client instrumentation: the connection gets
// the otelgrpc client stats handler (client spans, W3C trace context
// injection, status messages scrubbed from spans). When disabled no handler is
// installed. Call before Init.
func (m *Module) SetTracing(enabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.statsHandler = nil
	if enabled {
		m.statsHandler = tracing.GRPCClientHandler()
	}
}

// Name returns the module identifier ("grpc-client:<name>").
func (m *Module) Name() string {
	return ModuleNamePrefix + m.name
}

// ClientName returns the configured client name (the `<name>` in grpc_clients.<name>).
func (m *Module) ClientName() string {
	return m.name
}

// Init creates the client connection. grpc.NewClient does not connect yet: the
// connection is established on the first call and re-established as needed, so
// Init does not fail when the peer is down. Init is idempotent.
func (m *Module) Init(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.conn != nil {
		return nil
	}

	logger.Log().Infof("initializing %s module", m.Name())

	if m.config == nil || m.config.Address == "" {
		return fmt.Errorf("%s: address is required", m.Name())
	}

	opts, err := dialOptions(m.config, m.statsHandler)
	if err != nil {
		return fmt.Errorf("%s: %w", m.Name(), err)
	}

	conn, err := grpc.NewClient(m.config.Address, opts...)
	if err != nil {
		return fmt.Errorf("%s: create client for %s: %w", m.Name(), m.config.Address, err)
	}

	m.conn = conn

	logger.Log().Infof("%s module initialized (address: %s)", m.Name(), m.config.Address)
	return nil
}

// dialOptions builds the connection options from the client config. It is the
// single place where a client's transport credentials are set. A non-nil
// statsHandler (the tracing handler) is installed on the connection.
func dialOptions(cfg *config.GRPCClientConfig, statsHandler stats.Handler) ([]grpc.DialOption, error) {
	// TLS / mTLS per cfg.TLS with certificate reload; plaintext when disabled.
	// Missing or invalid certificate files fail here, so at Init.
	creds, err := transportCredentials(cfg.TLS)
	if err != nil {
		return nil, err
	}
	opts := []grpc.DialOption{grpc.WithTransportCredentials(creds)}

	if cfg.Timeout != "" {
		timeout, err := time.ParseDuration(cfg.Timeout)
		if err != nil {
			return nil, fmt.Errorf("parse timeout: %w", err)
		}
		if timeout > 0 {
			opts = append(opts, grpc.WithChainUnaryInterceptor(timeoutInterceptor(timeout)))
		}
	}

	if ka := cfg.KeepAlive; ka != nil {
		kacp := keepalive.ClientParameters{PermitWithoutStream: ka.PermitWithoutStream}
		var err error
		if ka.Time != "" {
			if kacp.Time, err = time.ParseDuration(ka.Time); err != nil {
				return nil, fmt.Errorf("parse keep-alive time: %w", err)
			}
		}
		if ka.Timeout != "" {
			if kacp.Timeout, err = time.ParseDuration(ka.Timeout); err != nil {
				return nil, fmt.Errorf("parse keep-alive timeout: %w", err)
			}
		}
		opts = append(opts, grpc.WithKeepaliveParams(kacp))
	}

	if statsHandler != nil {
		opts = append(opts, grpc.WithStatsHandler(statsHandler))
	}

	return opts, nil
}

// timeoutInterceptor caps every unary call at the client's timeout. A caller
// deadline that is earlier is kept (context.WithTimeout never extends one), so
// the timeout is a per-call upper limit, also for calls made from inside a
// handler that inherited a longer inbound deadline. Streams are not limited
// (they are often long-lived); set a deadline on their context.
func timeoutInterceptor(timeout time.Duration) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn,
		invoker grpc.UnaryInvoker, opts ...grpc.CallOption,
	) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

// Start is a no-op: the connection needs no background workers of its own.
func (m *Module) Start(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	logger.Log().Infof("starting %s module", m.Name())
	return nil
}

// Stop closes the connection. It is idempotent. The connection is closed even
// when ctx is already done (conn.Close does not block), so a late shutdown
// does not leak it; the ctx error is returned afterwards.
func (m *Module) Stop(ctx context.Context) error {
	logger.Log().Infof("stopping %s module", m.Name())

	m.mu.Lock()
	conn := m.conn
	m.conn = nil
	m.mu.Unlock()

	if conn != nil {
		if err := conn.Close(); err != nil {
			return fmt.Errorf("%s: close connection: %w", m.Name(), err)
		}
	}

	logger.Log().Infof("%s module stopped", m.Name())
	if ctx != nil {
		return ctx.Err()
	}
	return nil
}

// HealthCheck reports whether the client is usable: initialized and not shut
// down. It deliberately does not fail while the peer is unreachable, so one
// down peer does not make this service report unhealthy (and get restarted or
// taken out of rotation); calls to the peer fail with codes.Unavailable instead.
func (m *Module) HealthCheck(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.conn == nil {
		return fmt.Errorf("%s: %w", m.Name(), ErrNotInitialized)
	}
	if state := m.conn.GetState(); state == connectivity.Shutdown {
		return fmt.Errorf("%s: connection is %s", m.Name(), state)
	}
	return nil
}

// Conn returns the client connection, for building generated gRPC stubs.
func (m *Module) Conn() (grpc.ClientConnInterface, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.conn == nil {
		return nil, fmt.Errorf("%s: %w", m.Name(), ErrNotInitialized)
	}
	return m.conn, nil
}
