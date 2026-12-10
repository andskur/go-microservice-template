package internal

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"microservice-template/config"
	grpcclientmod "microservice-template/internal/grpcclient"
	"microservice-template/pkg/logger"
)

func clientConfig(address string) *config.GRPCClientConfig {
	return &config.GRPCClientConfig{
		Enabled:   true,
		Address:   address,
		Timeout:   "5s",
		KeepAlive: &config.KeepAliveConfig{Time: "10s", Timeout: "1s"},
	}
}

func TestApp_Init_NamedGRPCClients(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatal(err)
	}
	app.config.GRPCClients = map[string]*config.GRPCClientConfig{
		"waitlist":      clientConfig("localhost:19191"),
		"oracle":        clientConfig("localhost:19192"),
		"notifications": {Address: "localhost:19193"}, // declared but disabled
	}

	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = app.Stop() })

	// service + one module per enabled client
	if got := app.modules.Count(); got != 3 {
		t.Fatalf("expected 3 modules (2 clients + service), got %d", got)
	}
	if got, want := app.GRPCClients().Names(), []string{"oracle", "waitlist"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("GRPCClients().Names() = %v, want %v", got, want)
	}

	health := app.modules.HealthCheckAll(context.Background())
	for _, name := range []string{"grpc-client:oracle", "grpc-client:waitlist"} {
		err, ok := health[name]
		if !ok {
			t.Fatalf("health check %q missing; got %v", name, health)
		}
		if err != nil {
			t.Fatalf("health check %q: %v", name, err)
		}
	}

	if _, err := grpcclientmod.Client(app.GRPCClients(), "waitlist", healthpb.NewHealthClient); err != nil {
		t.Fatalf("Client(waitlist): %v", err)
	}
	if _, err := grpcclientmod.Client(app.GRPCClients(), "notifications", healthpb.NewHealthClient); !errors.Is(
		err, grpcclientmod.ErrClientNotConfigured) {
		t.Fatalf("disabled client: expected ErrClientNotConfigured, got %v", err)
	}
}

func TestApp_Init_LegacyGRPCClient(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatal(err)
	}
	app.config.GRPCClient = clientConfig("localhost:19194")

	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = app.Stop() })

	if got, want := app.GRPCClients().Names(), []string{grpcclientmod.UsersClientName}; !reflect.DeepEqual(got, want) {
		t.Fatalf("legacy grpc_client: Names() = %v, want %v", got, want)
	}
}

func TestApp_Init_GRPCClientConfigErrors(t *testing.T) {
	tests := map[string]*config.GRPCClientConfig{
		"address is required": {Enabled: true},
		"parse timeout":       {Enabled: true, Address: "localhost:1", Timeout: "later"},
	}

	for want, cfg := range tests {
		t.Run(want, func(t *testing.T) {
			app, err := NewApplication()
			if err != nil {
				t.Fatal(err)
			}
			app.config.GRPCClients = map[string]*config.GRPCClientConfig{"oracle": cfg}

			err = app.Init()
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("expected error containing %q, got %v", want, err)
			}
		})
	}
}

// stopProbe is a stand-in transport registered after Init. When it is stopped
// it records whether the gRPC client connections were still open.
type stopProbe struct {
	clients    *grpcclientmod.Clients
	openOnStop map[string]bool
}

func (p *stopProbe) Name() string                      { return "probe-transport" }
func (p *stopProbe) Init(context.Context) error        { return nil }
func (p *stopProbe) Start(context.Context) error       { return nil }
func (p *stopProbe) HealthCheck(context.Context) error { return nil }
func (p *stopProbe) Stop(ctx context.Context) error {
	p.openOnStop = make(map[string]bool)
	for _, mod := range p.clients.Modules() {
		p.openOnStop[mod.ClientName()] = mod.HealthCheck(ctx) == nil
	}
	return nil
}

func TestApp_GRPCClientsStopAfterTransports(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatal(err)
	}
	app.config.GRPCClients = map[string]*config.GRPCClientConfig{
		"waitlist": clientConfig("localhost:19195"),
		"oracle":   clientConfig("localhost:19196"),
	}
	app.config.HTTP = &config.HTTPConfig{
		Enabled:   true,
		Host:      "127.0.0.1",
		Port:      0,
		Timeout:   "5s",
		CORS:      &config.CORSConfig{Enabled: false},
		RateLimit: &config.RateLimitConfig{Enabled: false},
	}
	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	// Registration order: clients (infrastructure) before service and transports,
	// so StopAll (LIFO) stops transports first.
	mods := app.modules.List()
	order := make([]string, 0, len(mods))
	for _, mod := range mods {
		order = append(order, mod.Name())
	}
	want := []string{"grpc-client:oracle", "grpc-client:waitlist", "service", "http"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("registration order = %v, want %v", order, want)
	}

	probe := &stopProbe{clients: app.GRPCClients()}
	app.modules.Register(probe)

	if err := app.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	for _, name := range []string{"oracle", "waitlist"} {
		if !probe.openOnStop[name] {
			t.Errorf("client %q was closed before the transport stopped", name)
		}
		mod, _ := app.GRPCClients().Module(name)
		if err := mod.HealthCheck(context.Background()); !errors.Is(err, grpcclientmod.ErrNotInitialized) {
			t.Errorf("client %q still open after Stop: %v", name, err)
		}
	}
}

func TestApp_LegacyGRPCClientDeprecationWarning(t *testing.T) {
	tests := []struct {
		named    map[string]*config.GRPCClientConfig
		name     string
		wantWarn bool
	}{
		{name: "legacy used", wantWarn: true},
		{
			name:  "legacy ignored because users is declared",
			named: map[string]*config.GRPCClientConfig{"users": clientConfig("localhost:19197")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saved := logger.Log().ReplaceHooks(make(logrus.LevelHooks))
			t.Cleanup(func() { logger.Log().ReplaceHooks(saved) })
			hook := logtest.NewLocal(logger.Log().Logger)

			app, err := NewApplication()
			if err != nil {
				t.Fatal(err)
			}
			app.config.GRPCClient = clientConfig("localhost:19198")
			app.config.GRPCClients = tt.named
			if err := app.Init(); err != nil {
				t.Fatalf("Init: %v", err)
			}
			t.Cleanup(func() { _ = app.Stop() })

			warned := false
			for _, entry := range hook.AllEntries() {
				if strings.Contains(entry.Message, "grpc_client.* is deprecated") {
					warned = true
				}
			}
			if warned != tt.wantWarn {
				t.Fatalf("deprecation warning logged = %v, want %v", warned, tt.wantWarn)
			}
		})
	}
}
