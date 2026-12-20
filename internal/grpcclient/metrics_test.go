package grpcclient

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"google.golang.org/grpc"

	proto "microservice-template/api/proto/userservice"
	"microservice-template/config"
	"microservice-template/internal/metrics"
)

// Every named client gets the metrics interceptors, labeled with its own name;
// the client's timeout is applied inside them, so a capped call is recorded as
// DeadlineExceeded. Request contents (the email) never become labels.
func TestModule_MetricsPerNamedClient(t *testing.T) {
	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	proto.RegisterUserServiceServer(srv, &fakeUserService{uuid: uuid.Must(uuid.NewV4())})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	mm, err := metrics.NewModule(&config.MetricsConfig{})
	if err != nil {
		t.Fatalf("metrics.NewModule: %v", err)
	}

	cfg := testConfig(lis.Addr().String())
	cfg.Timeout = "200ms"
	clients := NewClients(map[string]*config.GRPCClientConfig{"users": cfg, "waitlist": cfg})
	ctx := context.Background()
	for _, mod := range clients.Modules() {
		cm, err := mm.GRPCClient(mod.ClientName())
		if err != nil {
			t.Fatalf("GRPCClient(%s): %v", mod.ClientName(), err)
		}
		mod.SetMetrics(cm)
		if err := mod.Init(ctx); err != nil {
			t.Fatalf("Init %s: %v", mod.Name(), err)
		}
		t.Cleanup(func() { _ = mod.Stop(context.Background()) })
	}

	users, err := Client(clients, "users", NewUserClient)
	if err != nil {
		t.Fatalf("Client(users): %v", err)
	}
	waitlist, err := Client(clients, "waitlist", NewUserClient)
	if err != nil {
		t.Fatalf("Client(waitlist): %v", err)
	}

	if _, err := users.GetUserByEmail(ctx, "known@example.com"); err != nil {
		t.Fatalf("users GetUserByEmail: %v", err)
	}
	if _, err := waitlist.GetUserByEmail(ctx, "nobody@example.com"); err == nil {
		t.Fatal("waitlist: expected not-found error")
	}
	if _, err := waitlist.GetUserByEmail(ctx, "slow@example.com"); err == nil {
		t.Fatal("waitlist: expected timeout error")
	}

	rec := httptest.NewRecorder()
	mm.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/metrics", nil))
	body := rec.Body.String()

	const method = `grpc_method="GetUserByEmail",grpc_service="userservice.UserService",grpc_type="unary"`
	for _, want := range []string{
		`grpc_client_handled_total{grpc_client="users",grpc_code="OK",` + method + `} 1`,
		`grpc_client_handled_total{grpc_client="waitlist",grpc_code="NotFound",` + method + `} 1`,
		`grpc_client_handled_total{grpc_client="waitlist",grpc_code="DeadlineExceeded",` + method + `} 1`,
		`grpc_client_handling_seconds_count{grpc_client="users",` + method + `} 1`,
		`grpc_client_handling_seconds_count{grpc_client="waitlist",` + method + `} 2`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("scrape output missing %q", want)
		}
	}
	if strings.Contains(body, "example.com") {
		t.Error("request data must not appear in metrics")
	}
}
