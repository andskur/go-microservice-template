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
