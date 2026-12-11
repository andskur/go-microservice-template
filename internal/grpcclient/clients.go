package grpcclient

import (
	"errors"
	"fmt"
	"sort"

	"google.golang.org/grpc"

	"microservice-template/config"
)

// ErrClientNotConfigured is returned when no enabled client has the requested name.
var ErrClientNotConfigured = errors.New("grpc client not configured")

// Clients is the set of named gRPC client modules. A nil *Clients is valid and
// holds no clients.
//
// Clients is immutable after NewClients and safe for concurrent use: the map is
// only read, and each Module guards its connection with its own lock. Adding a
// method that changes the set (e.g. Add) would need a lock.
type Clients struct {
	modules map[string]*Module
}

// NewClients creates one Module per entry of cfgs (see config.Scheme.EnabledGRPCClients).
// The modules still have to be registered with the module manager and initialized.
func NewClients(cfgs map[string]*config.GRPCClientConfig) *Clients {
	c := &Clients{modules: make(map[string]*Module, len(cfgs))}
	for name, cfg := range cfgs {
		c.modules[name] = NewModule(name, cfg)
	}
	return c
}

// Names returns the client names in sorted order.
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

// Modules returns the client modules sorted by client name, so registration
// (and therefore Init/Start/Stop) order is deterministic.
func (c *Clients) Modules() []*Module {
	names := c.Names()
	mods := make([]*Module, 0, len(names))
	for _, name := range names {
		mods = append(mods, c.modules[name])
	}
	return mods
}

// Len returns the number of clients.
func (c *Clients) Len() int {
	if c == nil {
		return 0
	}
	return len(c.modules)
}

// Module returns the module of the client called name.
func (c *Clients) Module(name string) (*Module, bool) {
	if c == nil {
		return nil, false
	}
	mod, ok := c.modules[name]
	return mod, ok
}

// Conn returns the connection of the client called name. It fails with
// ErrClientNotConfigured for an unknown name and ErrNotInitialized before Init.
func (c *Clients) Conn(name string) (grpc.ClientConnInterface, error) {
	mod, ok := c.Module(name)
	if !ok {
		return nil, fmt.Errorf("%q: %w", name, ErrClientNotConfigured)
	}
	return mod.Conn()
}

// Client returns a typed client for the client called name, built with
// newClient on its connection. newClient is usually a generated constructor:
//
//	waitlist, err := grpcclient.Client(clients, "waitlist", waitlistv1.NewWaitlistServiceClient)
//
// The result has the stub's own type, so no type assertion is needed. Call it
// after the client module is initialized (during application wiring).
func Client[T any](c *Clients, name string, newClient func(grpc.ClientConnInterface) T) (T, error) {
	var zero T
	conn, err := c.Conn(name)
	if err != nil {
		return zero, err
	}
	return newClient(conn), nil
}
