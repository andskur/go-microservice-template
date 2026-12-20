package internal

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"microservice-template/config"
	grpcclientmod "microservice-template/internal/grpcclient"
)

// With metrics enabled, every named gRPC client is instrumented and its series
// carry the client name. Health registers first and metrics right after it.
func TestApp_Init_MetricsForEveryNamedGRPCClient(t *testing.T) {
	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	app, err := NewApplication()
	if err != nil {
		t.Fatal(err)
	}
	app.config.Health = &config.HealthConfig{Enabled: true, Host: "127.0.0.1", Port: 0, ShutdownDelay: "0s"}
	app.config.Metrics = &config.MetricsConfig{Enabled: true, Host: "127.0.0.1", Port: 0, Path: "/metrics"}
	app.config.GRPCClients = map[string]*config.GRPCClientConfig{
		"oracle":   clientConfig(lis.Addr().String()),
		"waitlist": clientConfig(lis.Addr().String()),
	}
	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = app.Stop() })

	mods := app.modules.List()
	order := make([]string, 0, len(mods))
	for _, mod := range mods {
		order = append(order, mod.Name())
	}
	want := []string{"health", "metrics", "grpc-client:oracle", "grpc-client:waitlist", "service"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("registration order = %v, want %v", order, want)
	}

	ctx := context.Background()
	for _, name := range []string{"oracle", "waitlist"} {
		client, err := grpcclientmod.Client(app.GRPCClients(), name, healthpb.NewHealthClient)
		if err != nil {
			t.Fatalf("Client(%s): %v", name, err)
		}
		if _, err := client.Check(ctx, &healthpb.HealthCheckRequest{}); err != nil {
			t.Fatalf("%s Check: %v", name, err)
		}
	}

	rec := httptest.NewRecorder()
	app.metrics.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/metrics", nil))
	for _, name := range []string{"oracle", "waitlist"} {
		want := `grpc_client_handled_total{grpc_client="` + name + `",grpc_code="OK",grpc_method="Check",` +
			`grpc_service="grpc.health.v1.Health",grpc_type="unary"} 1`
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("scrape output missing %q", want)
		}
	}
}
