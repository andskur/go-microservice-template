package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-openapi/strfmt"

	"microservice-template/internal/http/models"
	"microservice-template/internal/reporter"
)

func TestReportingAuthorizer(t *testing.T) {
	const id = "8c2d6c7e-3f7a-4b8e-9d1a-2b3c4d5e6f70"

	tests := []struct {
		principal interface{}
		name      string
		wantID    string
	}{
		{name: "user principal", principal: &models.User{UUID: strfmt.UUID(id)}, wantID: id},
		{name: "nil principal", principal: nil, wantID: ""},
		{name: "unknown principal", principal: "token", wantID: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := reporter.WithScope(context.Background())
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)

			if err := reportingAuthorizer().Authorize(req, tt.principal); err != nil {
				t.Fatalf("Authorize: %v", err)
			}
			if got := reporter.ScopeFrom(ctx).UserID(); got != tt.wantID {
				t.Fatalf("user id = %q, want %q", got, tt.wantID)
			}
		})
	}
}

func TestReportedRoute(t *testing.T) {
	cfg := lifecycleConfig()
	module := NewModule(cfg, &mockService{}, nil)
	if err := module.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}
	route := reportedRoute(module.api.Context())

	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "route template", path: "/api/v1/users?email=jane@example.com", want: "/api/v1/users"},
		{name: "versioned health", path: "/api/v1/health", want: "/api/v1/health"},
		{name: "health alias", path: HealthAliasPath, want: HealthAliasPath},
		{name: "unmatched", path: "/share/secret-token", want: unmatchedRoute},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, tt.path, nil)
			if got := route(req); got != tt.want {
				t.Fatalf("route(%s) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}
