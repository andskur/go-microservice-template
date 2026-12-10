package internal

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"microservice-template/config"
	grpcclientmod "microservice-template/internal/grpcclient"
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
