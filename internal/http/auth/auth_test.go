package auth

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-openapi/errors"

	"microservice-template/internal/auth"
	"microservice-template/internal/http/models"
)

// fakeValidator returns a fixed result and records the token it saw.
type fakeValidator struct {
	principal *auth.Principal
	err       error
	gotToken  string
}

func (f *fakeValidator) Validate(_ context.Context, token string) (*auth.Principal, error) {
	f.gotToken = token
	return f.principal, f.err
}

func TestNewAuth(t *testing.T) {
	tests := []struct {
		name        string
		adminEmails []string
		mocked      bool
	}{
		{name: "no admins", adminEmails: []string{}},
		{name: "admins", adminEmails: []string{"admin1@example.com", "admin2@example.com"}},
		{name: "mock mode", mocked: true, adminEmails: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := NewAuth(nil, tt.mocked, tt.adminEmails)
			if a.mocked != tt.mocked {
				t.Errorf("expected mocked=%v, got %v", tt.mocked, a.mocked)
			}
			if len(a.admins) != len(tt.adminEmails) {
				t.Errorf("expected %d admins, got %d", len(tt.adminEmails), len(a.admins))
			}
		})
	}
}

func TestAuth_CheckAuthCtx(t *testing.T) {
	principal := &auth.Principal{UserID: "u1", Email: "u1@example.com", Claims: map[string]string{"name": "U One"}}

	tests := []struct {
		validator  *fakeValidator
		name       string
		token      string
		wantToken  string
		wantCode   int32 // 0 = success
		nilValidat bool
	}{
		{name: "valid token", token: "Bearer abc", validator: &fakeValidator{principal: principal}, wantToken: "abc"},
		{name: "valid token without prefix", token: "abc", validator: &fakeValidator{principal: principal},
			wantToken: "abc"},
		{name: "empty token", token: "Bearer ", validator: &fakeValidator{principal: principal},
			wantCode: http.StatusUnauthorized},
		{name: "no auth service", token: "Bearer abc", nilValidat: true, wantCode: http.StatusUnauthorized},
		{name: "invalid token", token: "Bearer abc",
			validator: &fakeValidator{err: fmt.Errorf("%w: expired", auth.ErrUnauthenticated)},
			wantCode:  http.StatusUnauthorized},
		{name: "auth service unavailable", token: "Bearer abc",
			validator: &fakeValidator{err: fmt.Errorf("%w: down", auth.ErrUnavailable)},
			wantCode:  http.StatusServiceUnavailable},
		{name: "internal error", token: "Bearer abc",
			validator: &fakeValidator{err: stderrors.New("boom")},
			wantCode:  http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var v auth.Validator
			if !tt.nilValidat {
				v = tt.validator
			}
			a := NewAuth(v, false, nil)

			ctx, user, err := a.CheckAuthCtx(context.Background(), tt.token)
			if tt.wantCode != 0 {
				assertAuthError(ctx, t, user, err, tt.wantCode)
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.validator.gotToken != tt.wantToken {
				t.Errorf("validator saw token %q, want %q", tt.validator.gotToken, tt.wantToken)
			}
			u, ok := user.(*models.User)
			if !ok || string(u.UUID) != "u1" || string(*u.Email) != "u1@example.com" || *u.Name != "U One" {
				t.Fatalf("unexpected user: %#v", user)
			}
			if auth.FromContext(ctx) != principal {
				t.Fatal("principal not stored in context")
			}
		})
	}
}

func assertAuthError(ctx context.Context, t *testing.T, user any, err error, wantCode int32) {
	t.Helper()
	var apiErr errors.Error
	if !stderrors.As(err, &apiErr) || apiErr.Code() != wantCode {
		t.Fatalf("got error %v, want code %d", err, wantCode)
	}
	if user != nil {
		t.Fatalf("expected no user on error, got %v", user)
	}
	if auth.FromContext(ctx) != nil {
		t.Fatal("principal must not be set on error")
	}
}

func TestAuth_CheckAuth_MockMode(t *testing.T) {
	// The validator must not be consulted in mock mode.
	a := NewAuth(&fakeValidator{err: auth.ErrUnavailable}, true, nil)

	for _, token := range []string{"Bearer test-token", "test-token"} {
		user, err := a.CheckAuth(token)
		if err != nil {
			t.Fatalf("CheckAuth(%q) failed in mock mode: %v", token, err)
		}
		if string(user.UUID) != "fa734dc4-22e6-41c5-a913-30c302c1ca68" ||
			string(*user.Email) != "test@example.com" || *user.Name != "Test User" || *user.Status != "active" {
			t.Fatalf("unexpected mock user: %+v", user)
		}
	}

	ctx, _, err := a.CheckAuthCtx(context.Background(), "Bearer x")
	if err != nil {
		t.Fatal(err)
	}
	if p := auth.FromContext(ctx); p == nil || p.UserID != "fa734dc4-22e6-41c5-a913-30c302c1ca68" {
		t.Fatalf("mock principal not in context: %+v", p)
	}
}

// TestAuth_Authenticator checks the go-swagger authenticator: the principal
// reaches the request context and the error status is preserved.
func TestAuth_Authenticator(t *testing.T) {
	for _, tc := range []struct {
		validator *fakeValidator
		name      string
		wantCode  int32
	}{
		{name: "ok", validator: &fakeValidator{principal: &auth.Principal{UserID: "u1"}}},
		{name: "unavailable", validator: &fakeValidator{err: auth.ErrUnavailable},
			wantCode: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authenticator := NewAuth(tc.validator, false, nil).Authenticator("Authorization", "header", nil)

			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer abc")

			applies, user, err := authenticator.Authenticate(req)
			if !applies {
				t.Fatal("authenticator does not apply")
			}
			if tc.wantCode != 0 {
				var apiErr errors.Error
				if !stderrors.As(err, &apiErr) || apiErr.Code() != tc.wantCode {
					t.Fatalf("got %v, want code %d", err, tc.wantCode)
				}
				return
			}
			if err != nil || user == nil {
				t.Fatalf("unexpected result: %v, %v", user, err)
			}
			if p := auth.FromContext(req.Context()); p == nil || p.UserID != "u1" {
				t.Fatalf("principal not in request context: %+v", p)
			}
		})
	}
}

func TestAuth_IsAdmin(t *testing.T) {
	a := NewAuth(nil, false, []string{"admin1@example.com", "admin2@example.com"})

	tests := []struct {
		email    string
		expected bool
	}{
		{"admin1@example.com", true},
		{"admin2@example.com", true},
		{"user@example.com", false},
		{"", false},
		{"ADMIN1@EXAMPLE.COM", false}, // case-sensitive
	}

	for _, tt := range tests {
		if got := a.IsAdmin(tt.email); got != tt.expected {
			t.Errorf("IsAdmin(%q) = %v, want %v", tt.email, got, tt.expected)
		}
	}
}

func TestUserFromPrincipal_Minimal(t *testing.T) {
	u := UserFromPrincipal(&auth.Principal{UserID: "u1"})
	if string(u.UUID) != "u1" || u.Email != nil || u.Name != nil || *u.Status != "active" {
		t.Fatalf("unexpected user: %+v", u)
	}
}
