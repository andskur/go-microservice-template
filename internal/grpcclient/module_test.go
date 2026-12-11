package grpcclient

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"microservice-template/config"
)

func testConfig(address string) *config.GRPCClientConfig {
	return &config.GRPCClientConfig{
		Address: address,
		Timeout: "5s",
		Enabled: true,
		KeepAlive: &config.KeepAliveConfig{
			Time:                "10s",
			Timeout:             "1s",
			PermitWithoutStream: true,
		},
	}
}

// startHealthServer starts a gRPC server with the standard health service on a
// local port and returns its address.
func startHealthServer(t *testing.T) string {
	t.Helper()
	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return lis.Addr().String()
}

func TestModule_Name(t *testing.T) {
	mod := NewModule("waitlist", testConfig("localhost:9090"))

	if got := mod.Name(); got != "grpc-client:waitlist" {
		t.Errorf("Name() = %q, want %q", got, "grpc-client:waitlist")
	}
	if got := mod.ClientName(); got != "waitlist" {
		t.Errorf("ClientName() = %q, want %q", got, "waitlist")
	}
}

func TestModule_Lifecycle(t *testing.T) {
	// No server needed: the connection is lazy.
	mod := NewModule("oracle", testConfig("localhost:19090"))
	ctx := context.Background()

	if err := mod.HealthCheck(ctx); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("HealthCheck before Init: expected ErrNotInitialized, got %v", err)
	}
	if _, err := mod.Conn(); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("Conn before Init: expected ErrNotInitialized, got %v", err)
	}

	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	first, err := mod.Conn()
	if err != nil {
		t.Fatalf("Conn after Init: %v", err)
	}

	// Init is idempotent and keeps the connection.
	if err := mod.Init(ctx); err != nil {
		t.Fatalf("second Init failed: %v", err)
	}
	if second, _ := mod.Conn(); second != first {
		t.Fatal("second Init replaced the connection")
	}

	if err := mod.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if err := mod.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck after Init: %v", err)
	}

	if err := mod.Stop(ctx); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if err := mod.HealthCheck(ctx); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("HealthCheck after Stop: expected ErrNotInitialized, got %v", err)
	}
	// Stop is idempotent.
	if err := mod.Stop(ctx); err != nil {
		t.Fatalf("second Stop failed: %v", err)
	}
}

func TestModule_CanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	mod := NewModule("oracle", testConfig("localhost:19090"))
	for name, fn := range map[string]func(context.Context) error{
		"Init": mod.Init, "Start": mod.Start, "Stop": mod.Stop, "HealthCheck": mod.HealthCheck,
	} {
		if err := fn(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: expected context.Canceled, got %v", name, err)
		}
	}
}

func TestModule_InitConfigErrors(t *testing.T) {
	tests := []struct {
		mutate func(*config.GRPCClientConfig)
		name   string
		want   string
	}{
		{name: "missing address", mutate: func(c *config.GRPCClientConfig) { c.Address = "" }, want: "address is required"},
		{name: "bad timeout", mutate: func(c *config.GRPCClientConfig) { c.Timeout = "soon" }, want: "parse timeout"},
		{
			name: "bad keep-alive time", want: "parse keep-alive time",
			mutate: func(c *config.GRPCClientConfig) { c.KeepAlive.Time = "x" },
		},
		{
			name: "bad keep-alive timeout", want: "parse keep-alive timeout",
			mutate: func(c *config.GRPCClientConfig) { c.KeepAlive.Timeout = "x" },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig("localhost:19090")
			tt.mutate(cfg)
			err := NewModule("oracle", cfg).Init(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected error containing %q, got %v", tt.want, err)
			}
		})
	}

	t.Run("nil config", func(t *testing.T) {
		if err := NewModule("oracle", nil).Init(context.Background()); err == nil {
			t.Fatal("expected error for nil config")
		}
	})

	t.Run("no keep-alive and no timeout", func(t *testing.T) {
		mod := NewModule("oracle", &config.GRPCClientConfig{Address: "localhost:19090"})
		if err := mod.Init(context.Background()); err != nil {
			t.Fatalf("Init failed: %v", err)
		}
		_ = mod.Stop(context.Background())
	})
}

func TestTimeoutInterceptor(t *testing.T) {
	interceptor := timeoutInterceptor(time.Minute)

	var gotDeadline time.Time
	var hasDeadline bool
	invoker := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
		gotDeadline, hasDeadline = ctx.Deadline()
		return nil
	}

	// No deadline: the default timeout is applied.
	if err := interceptor(context.Background(), "/m", nil, nil, nil, invoker); err != nil {
		t.Fatalf("interceptor: %v", err)
	}
	if !hasDeadline || time.Until(gotDeadline) > time.Minute || time.Until(gotDeadline) < 50*time.Second {
		t.Fatalf("expected a ~1m deadline, got %v (set: %v)", gotDeadline, hasDeadline)
	}

	// Later caller deadline (e.g. a longer inbound deadline): capped at the timeout.
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(2*time.Hour))
	defer cancel()
	if err := interceptor(ctx, "/m", nil, nil, nil, invoker); err != nil {
		t.Fatalf("interceptor: %v", err)
	}
	if !hasDeadline || time.Until(gotDeadline) > time.Minute || time.Until(gotDeadline) < 50*time.Second {
		t.Fatalf("expected a later caller deadline to be capped at ~1m, got %v", gotDeadline)
	}

	// Earlier caller deadline: kept as is.
	want := time.Now().Add(5 * time.Second)
	ctx2, cancel2 := context.WithDeadline(context.Background(), want)
	defer cancel2()
	if err := interceptor(ctx2, "/m", nil, nil, nil, invoker); err != nil {
		t.Fatalf("interceptor: %v", err)
	}
	if !gotDeadline.Equal(want) {
		t.Fatalf("expected earlier caller deadline %v to be kept, got %v", want, gotDeadline)
	}
}

func TestModule_StopClosesConnAfterContextDone(t *testing.T) {
	mod := NewModule("peer", testConfig("127.0.0.1:1"))
	if err := mod.Init(context.Background()); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := mod.Stop(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Stop with a done context: expected context.Canceled, got %v", err)
	}
	if _, err := mod.Conn(); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("expected the connection to be closed and cleared after Stop with a done context, got %v", err)
	}
}

func TestModule_CallsPeer(t *testing.T) {
	addr := startHealthServer(t)
	mod := NewModule("peer", testConfig(addr))
	ctx := context.Background()

	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	t.Cleanup(func() { _ = mod.Stop(ctx) })

	conn, err := mod.Conn()
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	resp, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("expected SERVING, got %v", resp.GetStatus())
	}
}
