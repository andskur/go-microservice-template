package http

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"microservice-template/internal/auth"
	"microservice-template/internal/grpcclient/mock"
	domainmodels "microservice-template/internal/models"
)

type stubValidator struct {
	principal *auth.Principal
	err       error
}

func (s stubValidator) Validate(context.Context, string) (*auth.Principal, error) {
	return s.principal, s.err
}

// TestModule_AuthService runs the real go-swagger pipeline: the status code
// chosen by the auth layer (incl. 503) reaches the client, and the principal
// reaches the handler's outgoing calls through the request context.
func TestModule_AuthService(t *testing.T) {
	tests := []struct {
		validator  auth.Validator
		name       string
		authHeader string
		wantCode   int
		mockAuth   bool
	}{
		{name: "no token", validator: stubValidator{principal: &auth.Principal{UserID: "u1"}},
			wantCode: http.StatusUnauthorized},
		{name: "valid token", validator: stubValidator{principal: &auth.Principal{UserID: "u1"}},
			authHeader: "Bearer good", wantCode: http.StatusOK},
		{name: "invalid token", validator: stubValidator{err: auth.ErrUnauthenticated},
			authHeader: "Bearer bad", wantCode: http.StatusUnauthorized},
		{name: "auth service unavailable", validator: stubValidator{err: fmt.Errorf("%w: down", auth.ErrUnavailable)},
			authHeader: "Bearer x", wantCode: http.StatusServiceUnavailable},
		{name: "auth service disabled", authHeader: "Bearer x", wantCode: http.StatusUnauthorized},
		{name: "mock auth", authHeader: "Bearer anything", mockAuth: true, wantCode: http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var seen *auth.Principal
			client := &mock.GRPCClient{
				GetUserByEmailFunc: func(ctx context.Context, email string) (*domainmodels.User, error) {
					seen = auth.FromContext(ctx)
					return &domainmodels.User{Email: email, Name: "n", Status: domainmodels.UserActive}, nil
				},
			}

			cfg := lifecycleConfig()
			cfg.MockAuth = tc.mockAuth
			cfg.RateLimit.Enabled = false
			m := NewModule(cfg, &mockService{}, client)
			m.SetAuthValidator(tc.validator)
			startModule(t, m)

			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
				"http://"+m.Addr().String()+"/api/v1/users?email=a@example.com", nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			req.Header.Set("X-Auth-User-Id", "spoofed")

			resp, err := testClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()

			if resp.StatusCode != tc.wantCode {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.wantCode)
			}
			if tc.wantCode == http.StatusOK && (seen == nil || seen.UserID == "spoofed") {
				t.Fatalf("handler context principal = %+v, want the validated one", seen)
			}
		})
	}
}

func startModule(t *testing.T, m *Module) {
	t.Helper()
	ctx := context.Background()
	if err := m.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.Stop(stopCtx)
	})
}
