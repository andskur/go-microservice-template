package websocket

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	"microservice-template/config"
	"microservice-template/internal/auth"
	"microservice-template/internal/grpcclient"
)

// tokenValidator accepts "good", reports "down" as unavailable and rejects anything else.
type tokenValidator struct{}

func (tokenValidator) Validate(_ context.Context, token string) (*auth.Principal, error) {
	switch token {
	case "good":
		return &auth.Principal{UserID: "user-1", Email: "u1@example.com"}, nil
	case "down":
		return nil, fmt.Errorf("%w: test", auth.ErrUnavailable)
	default:
		return nil, auth.ErrUnauthenticated
	}
}

func authConfig(allowQuery bool) *config.WebSocketConfig {
	cfg := streamConfig()
	cfg.Auth = &config.WSAuthConfig{Enabled: true, AllowQueryToken: allowQuery}
	return cfg
}

func TestUpgradeAuth(t *testing.T) {
	tests := []struct {
		header       http.Header
		name         string
		query        string
		wantProtocol string
		wantStatus   int // 0 = upgraded
		allowQuery   bool
		disabled     bool
	}{
		{name: "auth disabled accepts anyone", disabled: true},
		{name: "missing token", wantStatus: http.StatusUnauthorized},
		{name: "authorization header", header: http.Header{"Authorization": {"Bearer good"}}},
		{name: "invalid token", header: http.Header{"Authorization": {"Bearer bad"}},
			wantStatus: http.StatusUnauthorized},
		{name: "non-bearer authorization", header: http.Header{"Authorization": {"Basic good"}},
			wantStatus: http.StatusUnauthorized},
		{name: "auth service unavailable", header: http.Header{"Authorization": {"Bearer down"}},
			wantStatus: http.StatusServiceUnavailable},
		{name: "subprotocol (browsers)", header: http.Header{"Sec-WebSocket-Protocol": {"bearer, good"}},
			wantProtocol: BearerSubprotocol},
		{name: "subprotocol with invalid token", header: http.Header{"Sec-WebSocket-Protocol": {"bearer, bad"}},
			wantStatus: http.StatusUnauthorized},
		{name: "query token not allowed by default", query: "?token=good", wantStatus: http.StatusUnauthorized},
		{name: "query token allowed", query: "?token=good", allowQuery: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := authConfig(tc.allowQuery)
			if tc.disabled {
				cfg.Auth.Enabled = false
			}
			srv, url := startTestServer(t, cfg, tokenValidator{})
			srv.handlers.RegisterStreamHandler("whoami", whoami)

			conn, resp, err := websocket.DefaultDialer.Dial(url+tc.query, tc.header)
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			if tc.wantStatus != 0 {
				assertRejected(t, conn, resp, err, tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			if got := conn.Subprotocol(); got != tc.wantProtocol {
				t.Errorf("subprotocol = %q, want %q", got, tc.wantProtocol)
			}

			wantUser := "user-1"
			if tc.disabled {
				wantUser = "<none>"
			}
			c := &wsClient{t: t, conn: conn}
			t.Cleanup(func() { _ = conn.Close() })
			c.expect(MsgTypeConnected, "", "")
			c.send(map[string]any{"type": "request", "request_id": "1", "method": "whoami"})
			if msg := c.expect(MsgTypeChunk, "1", ""); msg.Data != wantUser {
				t.Fatalf("principal = %v, want %s", msg.Data, wantUser)
			}
		})
	}
}

// whoami sends the user id of the request principal ("<none>" without auth).
func whoami(ctx context.Context, req *StreamRequest, send SendFunc) error {
	if auth.FromContext(ctx) != req.Principal {
		return &ClientError{Message: "context principal mismatch"}
	}
	if req.Principal == nil {
		return send("<none>")
	}
	return send(req.Principal.UserID)
}

func assertRejected(t *testing.T, conn *websocket.Conn, resp *http.Response, err error, wantStatus int) {
	t.Helper()
	if err == nil {
		_ = conn.Close()
		t.Fatal("expected the upgrade to be rejected")
	}
	if resp == nil || resp.StatusCode != wantStatus {
		t.Fatalf("status = %v, want %d", resp, wantStatus)
	}
}

func TestNewServer_AuthRequiresValidator(t *testing.T) {
	if _, err := NewServer(authConfig(false), nil, nil); err == nil {
		t.Fatal("expected an error when websocket.auth is enabled without a validator")
	}
	if _, err := NewServer(authConfig(false), nil, auth.MockValidator{}); err != nil {
		t.Fatalf("mock validator: %v", err)
	}
}

// TestRelayServerStream relays a real gRPC server stream (grpc.health.v1
// Watch over bufconn) and checks that the principal reaches the gRPC server
// and that canceling the request cancels the RPC.
func TestRelayServerStream(t *testing.T) {
	healthSrv := health.NewServer()
	var mu sync.Mutex
	var seenUserID []string
	streamEnded := make(chan struct{}, 1)

	lis := bufconn.Listen(1 << 20)
	gsrv := grpc.NewServer(grpc.StreamInterceptor(
		func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, h grpc.StreamHandler) error {
			md, _ := metadata.FromIncomingContext(ss.Context())
			mu.Lock()
			seenUserID = md.Get(auth.MetadataUserID)
			mu.Unlock()
			err := h(srv, ss)
			streamEnded <- struct{}{}
			return err
		}))
	grpc_health_v1.RegisterHealthServer(gsrv, healthSrv)
	go func() { _ = gsrv.Serve(lis) }()
	t.Cleanup(gsrv.Stop)

	conn, err := grpcclient.Dial(
		&config.GRPCClientConfig{Address: "passthrough:///bufnet", Timeout: "5s"},
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	srv, url := startTestServer(t, authConfig(false), tokenValidator{})
	srv.handlers.RegisterStreamHandler("health.watch", func(ctx context.Context, _ *StreamRequest, send SendFunc) error {
		stream, err := grpc_health_v1.NewHealthClient(conn).Watch(ctx, &grpc_health_v1.HealthCheckRequest{})
		if err != nil {
			return err
		}
		return RelayServerStream(stream.Recv, send)
	})

	c := dialClient(t, url, http.Header{"Authorization": {"Bearer good"}})
	c.send(map[string]any{"type": "request", "request_id": "w", "method": "health.watch"})

	if msg := c.expect(MsgTypeChunk, "w", ""); fmt.Sprint(msg.Data) != "map[status:SERVING]" {
		t.Fatalf("first chunk = %v", msg.Data)
	}
	healthSrv.SetServingStatus("", grpc_health_v1.HealthCheckResponse_NOT_SERVING)
	if msg := c.expect(MsgTypeChunk, "w", ""); fmt.Sprint(msg.Data) != "map[status:NOT_SERVING]" {
		t.Fatalf("second chunk = %v", msg.Data)
	}

	mu.Lock()
	if len(seenUserID) != 1 || seenUserID[0] != "user-1" {
		t.Errorf("gRPC server saw %s = %v, want [user-1]", auth.MetadataUserID, seenUserID)
	}
	mu.Unlock()

	c.send(map[string]any{"type": "cancel", "request_id": "w"})
	c.expect(MsgTypeError, "w", ErrMsgRequestCanceled)
	select {
	case <-streamEnded: // canceling the request canceled the RPC
	case <-time.After(testTimeout):
		t.Fatal("gRPC stream not canceled")
	}
}
