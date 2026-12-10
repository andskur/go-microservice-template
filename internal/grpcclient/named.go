package grpcclient

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"

	"microservice-template/config"
	"microservice-template/pkg/logger"
)

var (
	// ErrUnknownClient is returned by Clients.Conn for a name that is not configured or not enabled.
	ErrUnknownClient = errors.New("unknown grpc client")
	// ErrClientNotReady is returned by Clients.Conn before Init or after Stop.
	ErrClientNotReady = errors.New("grpc client not initialized")
)

// NamedModule owns one named gRPC client connection (grpc_clients.<name>)
// and implements module.Module. It is protocol-agnostic: application code
// gets the *grpc.ClientConn (via Clients.Conn) and builds generated stubs on it.
type NamedModule struct {
	config *config.GRPCClientConfig
	conn   *grpc.ClientConn
	name   string
	mu     sync.RWMutex
}

// NewNamedModule creates a module for the named client.
func NewNamedModule(name string, cfg *config.GRPCClientConfig) *NamedModule {
	return &NamedModule{name: name, config: cfg}
}

// Name returns the module identifier, e.g. "grpc-client-billing".
func (m *NamedModule) Name() string {
	return "grpc-client-" + m.name
}

// ClientName returns the configured client name (the grpc_clients key).
func (m *NamedModule) ClientName() string {
	return m.name
}

// Init creates the client connection (lazy, no network I/O). Idempotent.
func (m *NamedModule) Init(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.conn != nil {
		return nil
	}

	logger.Log().Infof("initializing %s module", m.Name())

	conn, err := Dial(m.config)
	if err != nil {
		return fmt.Errorf("%s: %w", m.Name(), err)
	}
	m.conn = conn

	logger.Log().Infof("%s module initialized (address: %s)", m.Name(), m.config.Address)
	return nil
}

// Start begins connecting in the background so the first RPC does not pay
// the connection setup cost. It never blocks or fails on an unreachable peer.
func (m *NamedModule) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.conn == nil {
		return fmt.Errorf("%s: %w", m.Name(), ErrClientNotReady)
	}

	logger.Log().Infof("starting %s module", m.Name())
	m.conn.Connect()
	return nil
}

// Stop closes the connection. Idempotent.
func (m *NamedModule) Stop(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.conn == nil {
		return nil
	}

	logger.Log().Infof("stopping %s module", m.Name())

	err := m.conn.Close()
	m.conn = nil
	if err != nil {
		return fmt.Errorf("close %s connection: %w", m.Name(), err)
	}

	logger.Log().Infof("%s module stopped", m.Name())
	return nil
}

// HealthCheck reports whether the connection exists and is not shut down.
// It deliberately does not fail while the peer is unreachable (connecting or
// in transient failure): an outage of a downstream service should surface as
// RPC errors, not mark this service unhealthy.
func (m *NamedModule) HealthCheck(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.conn == nil {
		return ErrClientNotReady
	}
	if state := m.conn.GetState(); state == connectivity.Shutdown {
		return fmt.Errorf("connection to %s is %s", m.config.Address, state)
	}
	return nil
}

// Conn returns the client connection, or nil before Init / after Stop.
func (m *NamedModule) Conn() *grpc.ClientConn {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.conn
}

// Clients is the set of named gRPC client connections, injected into
// transports and other application code. A nil *Clients is an empty set.
type Clients struct {
	modules map[string]*NamedModule
}

// NewClients builds the set from named client modules.
func NewClients(modules ...*NamedModule) *Clients {
	c := &Clients{modules: make(map[string]*NamedModule, len(modules))}
	for _, m := range modules {
		c.modules[m.ClientName()] = m
	}
	return c
}

// Conn returns the connection of the named client. Build generated stubs on
// it, e.g. billingpb.NewBillingServiceClient(conn).
func (c *Clients) Conn(name string) (*grpc.ClientConn, error) {
	if c == nil {
		return nil, fmt.Errorf("%w: %q", ErrUnknownClient, name)
	}

	m, ok := c.modules[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownClient, name)
	}

	conn := m.Conn()
	if conn == nil {
		return nil, fmt.Errorf("%w: %q", ErrClientNotReady, name)
	}
	return conn, nil
}

// Names returns the sorted names of the clients in the set.
func (c *Clients) Names() []string {
	if c == nil {
		return nil
	}

	names := make([]string, 0, len(c.modules))
	for name := range c.modules {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// NewNamedModules creates a module for every enabled entry of cfgs, sorted by name.
func NewNamedModules(cfgs map[string]*config.GRPCClientConfig) []*NamedModule {
	names := make([]string, 0, len(cfgs))
	for name, cfg := range cfgs {
		if cfg != nil && cfg.Enabled {
			names = append(names, name)
		}
	}
	sort.Strings(names)

	modules := make([]*NamedModule, 0, len(names))
	for _, name := range names {
		modules = append(modules, NewNamedModule(name, cfgs[name]))
	}
	return modules
}
