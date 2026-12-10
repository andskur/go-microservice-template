package authclient

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"microservice-template/api/proto/authservice"
	"microservice-template/config"
	"microservice-template/internal/auth"
)

// fakeAuthService is an in-process AuthService.
type fakeAuthService struct {
	authservice.UnimplementedAuthServiceServer
	handle func(ctx context.Context, token string) (*authservice.ValidateTokenResponse, error)
	calls  atomic.Int32
}

func (f *fakeAuthService) ValidateToken(
	ctx context.Context, req *authservice.ValidateTokenRequest,
) (*authservice.ValidateTokenResponse, error) {
	f.calls.Add(1)
	return f.handle(ctx, req.GetToken())
}

// startFake serves fake on 127.0.0.1:0 and returns its address.
func startFake(t *testing.T, fake *fakeAuthService) string {
	t.Helper()

	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	authservice.RegisterAuthServiceServer(srv, fake)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	return lis.Addr().String()
}

func testConfig(addr string) *config.AuthServiceConfig {
	return &config.AuthServiceConfig{
		Enabled:   true,
		Address:   addr,
		Timeout:   "2s",
		CacheTTL:  "0s",
		CacheSize: 100,
	}
}

func initModule(t *testing.T, cfg *config.AuthServiceConfig) *Module {
	t.Helper()
	m := NewModule(cfg)
	if err := m.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	return m
}

func TestModule_Validate_StatusMapping(t *testing.T) {
	expires := time.Now().Add(time.Hour).Unix()

	tests := []struct {
		resp       *authservice.ValidateTokenResponse
		err        error
		wantErr    error // nil = success; errInternal = neither sentinel
		name       string
		token      string
		wantUserID string
		delay      time.Duration
	}{
		{
			name:  "valid token",
			token: "good",
			resp: &authservice.ValidateTokenResponse{
				UserId: "u1", Email: "u1@example.com", Roles: []string{"admin"},
				Claims: map[string]string{"name": "U One"}, ExpiresAt: expires,
			},
			wantUserID: "u1",
		},
		{name: "empty token", token: "", wantErr: auth.ErrUnauthenticated},
		{name: "unauthenticated", token: "t", err: status.Error(codes.Unauthenticated, "expired"),
			wantErr: auth.ErrUnauthenticated},
		{name: "invalid argument", token: "t", err: status.Error(codes.InvalidArgument, "malformed"),
			wantErr: auth.ErrUnauthenticated},
		{name: "permission denied", token: "t", err: status.Error(codes.PermissionDenied, "revoked"),
			wantErr: auth.ErrUnauthenticated},
		{name: "unavailable", token: "t", err: status.Error(codes.Unavailable, "down"),
			wantErr: auth.ErrUnavailable},
		{name: "deadline exceeded", token: "t", delay: 500 * time.Millisecond, wantErr: auth.ErrUnavailable},
		{name: "internal", token: "t", err: status.Error(codes.Internal, "bug"), wantErr: errInternal},
		{name: "empty user id", token: "t", resp: &authservice.ValidateTokenResponse{}, wantErr: errInternal},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeAuthService{handle: respond(tc.resp, tc.err, tc.delay)}
			cfg := testConfig(startFake(t, fake))
			if tc.delay > 0 {
				cfg.Timeout = "50ms"
			}
			m := initModule(t, cfg)

			p, err := m.Validate(context.Background(), tc.token)
			assertValidateResult(t, p, err, tc.wantErr, tc.wantUserID, expires)
		})
	}
}

func assertValidateResult(t *testing.T, p *auth.Principal, err, wantErr error, wantUserID string, expires int64) {
	t.Helper()
	switch {
	case wantErr == nil:
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if p.UserID != wantUserID || p.Email != "u1@example.com" || !p.HasRole("admin") ||
			p.Claims["name"] != "U One" || p.ExpiresAt.Unix() != expires {
			t.Fatalf("unexpected principal: %+v", p)
		}
	case errors.Is(wantErr, errInternal):
		if err == nil || errors.Is(err, auth.ErrUnauthenticated) || errors.Is(err, auth.ErrUnavailable) {
			t.Fatalf("expected internal error, got %v", err)
		}
	default:
		if !errors.Is(err, wantErr) {
			t.Fatalf("got %v, want %v", err, wantErr)
		}
	}
}

var errInternal = errors.New("internal")

// respond returns a fake handler answering with resp/err after delay (or ctx done).
func respond(
	resp *authservice.ValidateTokenResponse, err error, delay time.Duration,
) func(context.Context, string) (*authservice.ValidateTokenResponse, error) {
	return func(ctx context.Context, _ string) (*authservice.ValidateTokenResponse, error) {
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-ctx.Done():
			}
		}
		return resp, err
	}
}

func TestModule_Validate_Cache(t *testing.T) {
	fake := &fakeAuthService{handle: func(context.Context, string) (*authservice.ValidateTokenResponse, error) {
		return &authservice.ValidateTokenResponse{UserId: "u1"}, nil
	}}
	cfg := testConfig(startFake(t, fake))
	cfg.CacheTTL = "1m"
	m := initModule(t, cfg)

	for i := 0; i < 3; i++ {
		if _, err := m.Validate(context.Background(), "tok"); err != nil {
			t.Fatal(err)
		}
	}
	if got := fake.calls.Load(); got != 1 {
		t.Fatalf("RPC calls = %d, want 1 with cache", got)
	}
}

func TestModule_Validate_ServiceDown(t *testing.T) {
	// Reserve a port and close it so nothing listens there.
	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := lis.Addr().String()
	_ = lis.Close()

	m := initModule(t, testConfig(addr))
	if _, err := m.Validate(context.Background(), "tok"); !errors.Is(err, auth.ErrUnavailable) {
		t.Fatalf("got %v, want ErrUnavailable", err)
	}
}

func TestModule_Lifecycle(t *testing.T) {
	fake := &fakeAuthService{handle: func(context.Context, string) (*authservice.ValidateTokenResponse, error) {
		return &authservice.ValidateTokenResponse{UserId: "u1"}, nil
	}}
	m := NewModule(testConfig(startFake(t, fake)))
	ctx := context.Background()

	if m.Name() != "auth-client" {
		t.Errorf("Name = %q", m.Name())
	}
	if err := m.HealthCheck(ctx); !errors.Is(err, ErrNotReady) {
		t.Errorf("HealthCheck before Init = %v, want ErrNotReady", err)
	}
	if err := m.Start(ctx); !errors.Is(err, ErrNotReady) {
		t.Errorf("Start before Init = %v, want ErrNotReady", err)
	}
	if _, err := m.Validate(ctx, "tok"); !errors.Is(err, auth.ErrUnavailable) {
		t.Errorf("Validate before Init = %v, want ErrUnavailable", err)
	}

	for i := 0; i < 2; i++ { // idempotent
		if err := m.Init(ctx); err != nil {
			t.Fatalf("Init #%d: %v", i, err)
		}
	}
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := m.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	if _, err := m.Validate(ctx, "tok"); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	for i := 0; i < 2; i++ { // idempotent
		if err := m.Stop(ctx); err != nil {
			t.Fatalf("Stop #%d: %v", i, err)
		}
	}
	if err := m.HealthCheck(ctx); !errors.Is(err, ErrNotReady) {
		t.Errorf("HealthCheck after Stop = %v, want ErrNotReady", err)
	}
}

func TestModule_InitErrors(t *testing.T) {
	tests := []struct {
		cfg  *config.AuthServiceConfig
		name string
	}{
		{name: "nil config"},
		{name: "missing address", cfg: &config.AuthServiceConfig{Timeout: "1s"}},
		{name: "bad timeout", cfg: &config.AuthServiceConfig{Address: "localhost:1", Timeout: "soon"}},
		{name: "bad cache ttl", cfg: &config.AuthServiceConfig{Address: "localhost:1", Timeout: "1s", CacheTTL: "x"}},
		{name: "negative cache ttl", cfg: &config.AuthServiceConfig{Address: "localhost:1", Timeout: "1s", CacheTTL: "-1s"}},
		{name: "negative cache size", cfg: &config.AuthServiceConfig{Address: "localhost:1", Timeout: "1s", CacheSize: -1}},
		{name: "tls without files", cfg: &config.AuthServiceConfig{
			Address: "localhost:1", Timeout: "1s",
			TLS: &config.TLSConfig{Enabled: true, CertFile: "/missing.crt", KeyFile: "/missing.key"},
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := NewModule(tc.cfg).Init(context.Background()); err == nil {
				t.Fatal("expected Init error")
			}
		})
	}
}
