package auth_test

import (
	"context"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	"microservice-template/config"
	"microservice-template/internal/auth"
	"microservice-template/internal/grpcclient"
)

func TestMetadataRoundTrip(t *testing.T) {
	in := &auth.Principal{
		UserID:    "user-1",
		Email:     "ünïcode@example.com",
		Roles:     []string{"admin"},
		Claims:    map[string]string{"name": "Zoë"},
		ExpiresAt: time.Unix(1_800_000_000, 0),
	}

	md, err := auth.ToMetadata(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := auth.FromMetadata(md)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip mismatch:\n in  %+v\n out %+v", in, out)
	}
}

func TestFromMetadata(t *testing.T) {
	for _, tc := range []struct {
		md      metadata.MD
		name    string
		wantID  string
		wantErr bool
	}{
		{name: "empty", md: metadata.MD{}},
		{name: "user id only", md: metadata.Pairs(auth.MetadataUserID, "u1"), wantID: "u1"},
		{name: "bad claims", md: metadata.Pairs(auth.MetadataUserID, "u1", auth.MetadataClaims, "{"), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := auth.FromMetadata(tc.md)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			gotID := ""
			if p != nil {
				gotID = p.UserID
			}
			if gotID != tc.wantID {
				t.Fatalf("user id = %q, want %q", gotID, tc.wantID)
			}
		})
	}
}

func TestStripMetadata(t *testing.T) {
	md := metadata.Pairs(auth.MetadataUserID, "u1", auth.MetadataClaims, "{}", "x-auth-other", "x", "keep", "v")
	out := auth.StripMetadata(md)
	if len(out) != 1 || out.Get("keep")[0] != "v" {
		t.Fatalf("unexpected metadata after strip: %v", out)
	}
	if len(md) != 4 {
		t.Fatal("StripMetadata must not mutate its input")
	}
}

// capturingServer records the incoming metadata of every call.
type capturingServer struct {
	last metadata.MD
	mu   sync.Mutex
}

func (c *capturingServer) record(ctx context.Context) {
	md, _ := metadata.FromIncomingContext(ctx)
	c.mu.Lock()
	c.last = md
	c.mu.Unlock()
}

func (c *capturingServer) lastMD() metadata.MD {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// startServer starts a health server over bufconn and returns a connection
// built by grpcclient.Dial (which installs the principal interceptors).
func startServer(t *testing.T) (*grpc.ClientConn, *capturingServer) {
	t.Helper()

	capture := &capturingServer{}
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(
		grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo,
			h grpc.UnaryHandler) (any, error) {
			capture.record(ctx)
			return h(ctx, req)
		}),
		grpc.StreamInterceptor(func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo,
			h grpc.StreamHandler) error {
			capture.record(ss.Context())
			return h(srv, ss)
		}),
	)
	grpc_health_v1.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpcclient.Dial(
		&config.GRPCClientConfig{Address: "passthrough:///bufnet", Timeout: "5s"},
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return conn, capture
}

func TestClientInterceptors_PropagatePrincipal(t *testing.T) {
	conn, capture := startServer(t)
	client := grpc_health_v1.NewHealthClient(conn)
	principal := &auth.Principal{UserID: "user-42", Email: "a@example.com", Roles: []string{"admin"}}

	for _, tc := range []struct {
		ctx    context.Context
		name   string
		wantID string
	}{
		{name: "no principal", ctx: context.Background()},
		{name: "principal", ctx: auth.WithPrincipal(context.Background(), principal), wantID: "user-42"},
		{
			name: "principal replaces spoofed outgoing metadata",
			ctx: metadata.AppendToOutgoingContext(
				auth.WithPrincipal(context.Background(), principal), auth.MetadataUserID, "spoofed"),
			wantID: "user-42",
		},
	} {
		t.Run(tc.name+"/unary", func(t *testing.T) {
			if _, err := client.Check(tc.ctx, &grpc_health_v1.HealthCheckRequest{}); err != nil {
				t.Fatal(err)
			}
			assertPrincipalMD(t, capture.lastMD(), tc.wantID)
		})

		t.Run(tc.name+"/stream", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(tc.ctx, 5*time.Second)
			defer cancel()
			stream, err := client.Watch(ctx, &grpc_health_v1.HealthCheckRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := stream.Recv(); err != nil {
				t.Fatal(err)
			}
			assertPrincipalMD(t, capture.lastMD(), tc.wantID)
		})
	}
}

func assertPrincipalMD(t *testing.T, md metadata.MD, wantID string) {
	t.Helper()

	ids := md.Get(auth.MetadataUserID)
	if wantID == "" {
		if len(ids) != 0 || len(md.Get(auth.MetadataClaims)) != 0 {
			t.Fatalf("unexpected principal metadata: %v", md)
		}
		return
	}
	if len(ids) != 1 || ids[0] != wantID {
		t.Fatalf("%s = %v, want [%s]", auth.MetadataUserID, ids, wantID)
	}

	p, err := auth.FromMetadata(md)
	if err != nil {
		t.Fatal(err)
	}
	if p.Email != "a@example.com" || !p.HasRole("admin") {
		t.Fatalf("claims not propagated: %+v", p)
	}
}
