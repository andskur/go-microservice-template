package grpcclient

import (
	"context"
	"errors"
	"reflect"
	"testing"

	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"microservice-template/config"
)

func TestClients_Lookup(t *testing.T) {
	clients := NewClients(map[string]*config.GRPCClientConfig{
		"waitlist":      testConfig("localhost:19091"),
		"oracle":        testConfig("localhost:19092"),
		"notifications": testConfig("localhost:19093"),
	})

	if got, want := clients.Names(), []string{"notifications", "oracle", "waitlist"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Names() = %v, want %v", got, want)
	}
	if clients.Len() != 3 {
		t.Fatalf("Len() = %d, want 3", clients.Len())
	}

	mods := clients.Modules()
	for i, name := range []string{"notifications", "oracle", "waitlist"} {
		if mods[i].ClientName() != name {
			t.Fatalf("Modules()[%d] = %q, want %q (sorted by name)", i, mods[i].ClientName(), name)
		}
	}

	if mod, ok := clients.Module("oracle"); !ok || mod.Name() != "grpc-client:oracle" {
		t.Fatalf("Module(oracle) = %v, %v", mod, ok)
	}
	if _, ok := clients.Module("missing"); ok {
		t.Fatal("Module(missing) should not be found")
	}

	// Before Init the connection is not there yet.
	if _, err := clients.Conn("oracle"); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("Conn before Init: expected ErrNotInitialized, got %v", err)
	}
	if _, err := clients.Conn("missing"); !errors.Is(err, ErrClientNotConfigured) {
		t.Fatalf("Conn(missing): expected ErrClientNotConfigured, got %v", err)
	}
	if _, err := Client(clients, "missing", healthpb.NewHealthClient); !errors.Is(err, ErrClientNotConfigured) {
		t.Fatalf("Client(missing): expected ErrClientNotConfigured, got %v", err)
	}
}

func TestClients_Nil(t *testing.T) {
	var clients *Clients

	if clients.Len() != 0 || len(clients.Names()) != 0 || len(clients.Modules()) != 0 {
		t.Fatal("nil Clients should be empty")
	}
	if _, ok := clients.Module("x"); ok {
		t.Fatal("nil Clients should find nothing")
	}
	if _, err := Client(clients, "x", healthpb.NewHealthClient); !errors.Is(err, ErrClientNotConfigured) {
		t.Fatalf("expected ErrClientNotConfigured, got %v", err)
	}
}

func TestClient_TypedPerName(t *testing.T) {
	addrA := startHealthServer(t)
	addrB := startHealthServer(t)
	clients := NewClients(map[string]*config.GRPCClientConfig{
		"a": testConfig(addrA),
		"b": testConfig(addrB),
	})
	ctx := context.Background()

	for _, mod := range clients.Modules() {
		if err := mod.Init(ctx); err != nil {
			t.Fatalf("Init %s: %v", mod.Name(), err)
		}
	}
	t.Cleanup(func() {
		for _, mod := range clients.Modules() {
			_ = mod.Stop(ctx)
		}
	})

	for _, name := range []string{"a", "b"} {
		// The result is a healthpb.HealthClient: no type assertion needed.
		hc, err := Client(clients, name, healthpb.NewHealthClient)
		if err != nil {
			t.Fatalf("Client(%s): %v", name, err)
		}
		resp, err := hc.Check(ctx, &healthpb.HealthCheckRequest{})
		if err != nil {
			t.Fatalf("Check via %s: %v", name, err)
		}
		if resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
			t.Fatalf("%s: expected SERVING, got %v", name, resp.GetStatus())
		}
	}

	users, err := Client(clients, "a", NewUserClient)
	if err != nil || users == nil {
		t.Fatalf("Client(a, NewUserClient) = %v, %v", users, err)
	}
}
