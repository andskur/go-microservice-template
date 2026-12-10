package grpcclient

import (
	"context"
	"errors"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"

	"microservice-template/config"
)

// startHealthServer serves the standard health service on 127.0.0.1:0.
func startHealthServer(t *testing.T) string {
	t.Helper()

	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	srv := grpc.NewServer()
	grpc_health_v1.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	return lis.Addr().String()
}

func clientConfig(addr string) *config.GRPCClientConfig {
	return &config.GRPCClientConfig{
		Address: addr,
		Timeout: "5s",
		Enabled: true,
		KeepAlive: &config.KeepAliveConfig{
			Time:                "10s",
			Timeout:             "1s",
			PermitWithoutStream: true,
		},
	}
}

func TestDialOptions_Validation(t *testing.T) {
	tests := []struct {
		mutate  func(*config.GRPCClientConfig)
		name    string
		wantErr bool
	}{
		{name: "valid", mutate: func(*config.GRPCClientConfig) {}},
		{name: "no keep-alive", mutate: func(c *config.GRPCClientConfig) { c.KeepAlive = nil }},
		{name: "empty address", mutate: func(c *config.GRPCClientConfig) { c.Address = "" }, wantErr: true},
		{name: "bad timeout", mutate: func(c *config.GRPCClientConfig) { c.Timeout = "soon" }, wantErr: true},
		{name: "zero timeout", mutate: func(c *config.GRPCClientConfig) { c.Timeout = "0s" }, wantErr: true},
		{name: "bad keep-alive time", mutate: func(c *config.GRPCClientConfig) { c.KeepAlive.Time = "x" }, wantErr: true},
		{
			name:    "bad keep-alive timeout",
			mutate:  func(c *config.GRPCClientConfig) { c.KeepAlive.Timeout = "x" },
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := clientConfig("localhost:9090")
			tt.mutate(cfg)

			_, err := DialOptions(cfg)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}

	if _, err := DialOptions(nil); err == nil {
		t.Fatal("expected error for nil config")
	}
}

func TestDefaultTimeoutInterceptor(t *testing.T) {
	interceptor := defaultTimeoutInterceptor(time.Second)

	tests := []struct {
		ctx          func() (context.Context, context.CancelFunc)
		name         string
		wantDeadline time.Duration
	}{
		{
			name:         "adds deadline",
			ctx:          func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) },
			wantDeadline: time.Second,
		},
		{
			name: "keeps caller deadline",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), time.Hour)
			},
			wantDeadline: time.Hour,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := tt.ctx()
			defer cancel()

			var remaining time.Duration
			invoker := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
				deadline, ok := ctx.Deadline()
				if !ok {
					t.Fatal("expected a deadline")
				}
				remaining = time.Until(deadline)
				return nil
			}

			if err := interceptor(ctx, "/svc/M", nil, nil, nil, invoker); err != nil {
				t.Fatalf("interceptor: %v", err)
			}
			if remaining > tt.wantDeadline || remaining < tt.wantDeadline/2 {
				t.Fatalf("remaining %v, want about %v", remaining, tt.wantDeadline)
			}
		})
	}
}

func TestNamedModule_LifecycleAgainstRealServer(t *testing.T) {
	addr := startHealthServer(t)
	ctx := context.Background()

	mod := NewNamedModule("billing", clientConfig(addr))
	if mod.Name() != "grpc-client-billing" {
		t.Fatalf("unexpected name %q", mod.Name())
	}

	if err := mod.HealthCheck(ctx); !errors.Is(err, ErrClientNotReady) {
		t.Fatalf("health before Init = %v, want ErrClientNotReady", err)
	}
	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	first := mod.Conn()
	if err := mod.Init(ctx); err != nil || mod.Conn() != first {
		t.Fatalf("Init is not idempotent: %v", err)
	}
	if err := mod.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := mod.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}

	clients := NewClients(mod)
	conn, err := clients.Conn("billing")
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	resp, err := grpc_health_v1.NewHealthClient(conn).Check(ctx, &grpc_health_v1.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("health RPC: %v", err)
	}
	if resp.GetStatus() != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Fatalf("unexpected status %v", resp.GetStatus())
	}

	if err := mod.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := mod.Stop(ctx); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	if _, err := clients.Conn("billing"); !errors.Is(err, ErrClientNotReady) {
		t.Fatalf("Conn after Stop = %v, want ErrClientNotReady", err)
	}
	if err := mod.HealthCheck(ctx); !errors.Is(err, ErrClientNotReady) {
		t.Fatalf("health after Stop = %v, want ErrClientNotReady", err)
	}
}

func TestNamedModule_InitErrorIncludesName(t *testing.T) {
	cfg := clientConfig("")
	err := NewNamedModule("billing", cfg).Init(context.Background())
	if err == nil {
		t.Fatal("expected error for empty address")
	}
	if want := "grpc-client-billing"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not mention %q", err, want)
	}
}

func TestNamedModule_StartBeforeInit(t *testing.T) {
	err := NewNamedModule("billing", clientConfig("x:1")).Start(context.Background())
	if !errors.Is(err, ErrClientNotReady) {
		t.Fatalf("Start before Init = %v, want ErrClientNotReady", err)
	}
}

func TestClients_UnknownAndNil(t *testing.T) {
	var nilClients *Clients
	if _, err := nilClients.Conn("x"); !errors.Is(err, ErrUnknownClient) {
		t.Fatalf("nil Clients.Conn = %v, want ErrUnknownClient", err)
	}
	if names := nilClients.Names(); names != nil {
		t.Fatalf("nil Clients.Names = %v", names)
	}

	clients := NewClients(NewNamedModule("b", clientConfig("x:1")), NewNamedModule("a", clientConfig("x:1")))
	if _, err := clients.Conn("missing"); !errors.Is(err, ErrUnknownClient) {
		t.Fatalf("Conn(missing) = %v, want ErrUnknownClient", err)
	}
	if got := clients.Names(); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("Names = %v", got)
	}
}

func TestNewNamedModules_FiltersAndSorts(t *testing.T) {
	disabled := clientConfig("x:1")
	disabled.Enabled = false

	modules := NewNamedModules(map[string]*config.GRPCClientConfig{
		"zeta":     clientConfig("z:1"),
		"alpha":    clientConfig("a:1"),
		"disabled": disabled,
		"nil":      nil,
	})

	got := make([]string, 0, len(modules))
	for _, m := range modules {
		got = append(got, m.ClientName())
	}
	if !reflect.DeepEqual(got, []string{"alpha", "zeta"}) {
		t.Fatalf("modules = %v", got)
	}
}
