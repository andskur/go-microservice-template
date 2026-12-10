// Package auth adapts token validation (internal/auth) to the go-swagger
// security handler of the HTTP module.
package auth

import (
	"context"
	stderrors "errors"
	"net/http"
	"strings"

	"github.com/go-openapi/errors"
	"github.com/go-openapi/runtime"
	"github.com/go-openapi/runtime/security"
	"github.com/go-openapi/strfmt"
	"github.com/gofrs/uuid"

	"microservice-template/internal/auth"
	"microservice-template/internal/http/models"
	"microservice-template/pkg/logger"
)

// Messages returned to clients (kept generic on purpose).
const (
	msgUnauthorized = "unauthorized access or invalid credentials"
	msgUnavailable  = "authentication service unavailable"
	msgInternal     = "internal server error"
)

// Auth validates bearer tokens for the HTTP API.
type Auth struct {
	validator auth.Validator // nil when the auth service is disabled
	admins    map[string]struct{}
	mocked    bool
}

// NewAuth creates a new Auth instance. validator may be nil (auth service
// disabled): then every protected request is rejected with 401 unless
// mocked is true.
func NewAuth(validator auth.Validator, mocked bool, adminEmails []string) *Auth {
	adminsMap := make(map[string]struct{}, len(adminEmails))
	for _, email := range adminEmails {
		adminsMap[email] = struct{}{}
	}

	return &Auth{
		validator: validator,
		mocked:    mocked,
		admins:    adminsMap,
	}
}

// Authenticator returns a go-swagger API key authenticator that validates the
// token with CheckAuthCtx and stores the principal in the request context.
// Assign it to api.APIKeyAuthenticator; the generated per-scheme token
// function is not used (it has no access to the request context).
func (a *Auth) Authenticator(name, in string, _ security.TokenAuthentication) runtime.Authenticator {
	return security.APIKeyAuthCtx(name, in, a.CheckAuthCtx)
}

// CheckAuth validates a token and returns the user principal. It satisfies
// the generated api.JwtAuth signature; prefer Authenticator, which also puts
// the principal into the request context.
func (a *Auth) CheckAuth(token string) (*models.User, error) {
	_, user, err := a.check(context.Background(), token)
	return user, err
}

// CheckAuthCtx validates a token (with or without the "Bearer " prefix) and
// returns ctx carrying the principal (auth.FromContext) and the API user.
// Errors are go-openapi errors with the HTTP status: 401 for missing,
// invalid or expired tokens, 503 when the auth service is unavailable and
// 500 otherwise.
func (a *Auth) CheckAuthCtx(ctx context.Context, token string) (context.Context, any, error) {
	ctx, user, err := a.check(ctx, token)
	if err != nil {
		return ctx, nil, err
	}
	return ctx, user, nil
}

func (a *Auth) check(ctx context.Context, token string) (context.Context, *models.User, error) {
	if a.mocked {
		logger.Log().Debug("using mock authentication (bypassing the auth service)")
		return auth.WithPrincipal(ctx, MockPrincipal()), a.mockUser(), nil
	}

	token = strings.TrimSpace(strings.TrimPrefix(token, "Bearer "))
	if token == "" || a.validator == nil {
		return ctx, nil, errors.New(http.StatusUnauthorized, msgUnauthorized)
	}

	principal, err := a.validator.Validate(ctx, token)
	if err != nil {
		return ctx, nil, httpError(err)
	}

	return auth.WithPrincipal(ctx, principal), UserFromPrincipal(principal), nil
}

// httpError maps validation errors to go-openapi errors carrying the status code.
func httpError(err error) error {
	switch {
	case stderrors.Is(err, auth.ErrUnauthenticated):
		return errors.New(http.StatusUnauthorized, msgUnauthorized)
	case stderrors.Is(err, auth.ErrUnavailable):
		logger.Log().Warnf("token validation unavailable: %v", err)
		return errors.New(http.StatusServiceUnavailable, msgUnavailable)
	default:
		logger.Log().Errorf("token validation: %v", err)
		return errors.New(http.StatusInternalServerError, msgInternal)
	}
}

// IsAdmin checks if email belongs to admin user.
func (a *Auth) IsAdmin(email string) bool {
	_, ok := a.admins[email]
	return ok
}

// UserFromPrincipal converts the principal to the API user model
// (name from the "name" claim; status is always "active").
func UserFromPrincipal(p *auth.Principal) *models.User {
	status := "active"
	user := &models.User{
		UUID:   strfmt.UUID(p.UserID),
		Status: &status,
	}
	if p.Email != "" {
		email := strfmt.Email(p.Email)
		user.Email = &email
	}
	if name := p.Claims["name"]; name != "" {
		user.Name = &name
	}
	return user
}

// mockUserID is the fixed user id used by mock authentication.
var mockUserID = uuid.Must(uuid.FromString("FA734DC4-22E6-41C5-A913-30C302C1CA68")).String()

// MockPrincipal returns the principal used in mock mode (http.mock_auth=true).
func MockPrincipal() *auth.Principal {
	return &auth.Principal{
		UserID: mockUserID,
		Email:  "test@example.com",
		Claims: map[string]string{"name": "Test User"},
	}
}

// mockUser returns a mock user for testing without the auth service.
func (a *Auth) mockUser() *models.User {
	return UserFromPrincipal(MockPrincipal())
}
