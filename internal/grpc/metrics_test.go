package grpc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	grpcprom "github.com/grpc-ecosystem/go-grpc-middleware/providers/prometheus"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"

	"microservice-template/config"
)

func TestModule_Metrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	sm := grpcprom.NewServerMetrics()
	reg.MustRegister(sm)

	mod := NewModule(&config.GRPCConfig{
		Host: "127.0.0.1", Port: 0, Timeout: "5s",
		MaxSendMsgSize: 1024 * 1024, MaxRecvMsgSize: 1024 * 1024,
	}, nil)
	mod.SetMetrics(sm)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := mod.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = mod.Stop(context.Background()) })

	conn, err := grpc.NewClient(mod.server.listener.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if _, err := grpc_health_v1.NewHealthClient(conn).Check(ctx, &grpc_health_v1.HealthCheckRequest{}); err != nil {
		t.Fatalf("health check: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil)
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(rec, req)
	body := rec.Body.String()

	for _, want := range []string{
		`grpc_server_handled_total{grpc_code="OK",grpc_method="Check",grpc_service="grpc.health.v1.Health",` +
			`grpc_type="unary"} 1`,
		// Registered services are pre-initialized with zero values.
		`grpc_server_started_total{grpc_method="GetUserByEmail",grpc_service="userservice.UserService",` +
			`grpc_type="unary"} 0`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("scrape output missing %q", want)
		}
	}
}
