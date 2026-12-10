package auth

import (
	"context"
	"fmt"
)

// MockUserID is the fixed user id of the mock principal.
const MockUserID = "fa734dc4-22e6-41c5-a913-30c302c1ca68"

// MockPrincipal returns the principal used in mock mode (http.mock_auth=true).
func MockPrincipal() *Principal {
	return &Principal{
		UserID: MockUserID,
		Email:  "test@example.com",
		Claims: map[string]string{"name": "Test User"},
	}
}

// MockValidator accepts any non-empty token as MockPrincipal. For local
// development only (http.mock_auth=true).
type MockValidator struct{}

// Validate implements Validator.
func (MockValidator) Validate(_ context.Context, token string) (*Principal, error) {
	if token == "" {
		return nil, fmt.Errorf("%w: empty token", ErrUnauthenticated)
	}
	return MockPrincipal(), nil
}
