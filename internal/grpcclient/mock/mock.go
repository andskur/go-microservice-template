// Package mock provides a mock implementation of grpcclient.IClient for testing.
//
// Generated stubs fetched with grpcclient.Client are interfaces themselves
// (e.g. waitlistv1.WaitlistServiceClient), so handlers that take them can be
// tested with a hand-written fake of that interface; no connection is needed.
package mock

import (
	"context"

	"github.com/gofrs/uuid"

	"microservice-template/internal/grpcclient"
	"microservice-template/internal/models"
)

// GRPCClient is a mock implementation of grpcclient.IClient for testing.
type GRPCClient struct {
	GetUserByEmailFunc func(ctx context.Context, email string) (*models.User, error)
	GetUserByUUIDFunc  func(ctx context.Context, userUUID uuid.UUID) (*models.User, error)
	CreateUserFunc     func(ctx context.Context, user *models.User) (*models.User, error)
}

// Ensure GRPCClient implements grpcclient.IClient interface.
var _ grpcclient.IClient = (*GRPCClient)(nil)

// GetUserByEmail calls the mock function if set.
func (m *GRPCClient) GetUserByEmail(ctx context.Context, email string) (*models.User, error) {
	if m.GetUserByEmailFunc != nil {
		return m.GetUserByEmailFunc(ctx, email)
	}
	return nil, nil
}

// GetUserByUUID calls the mock function if set.
func (m *GRPCClient) GetUserByUUID(ctx context.Context, userUUID uuid.UUID) (*models.User, error) {
	if m.GetUserByUUIDFunc != nil {
		return m.GetUserByUUIDFunc(ctx, userUUID)
	}
	return nil, nil
}

// CreateUser calls the mock function if set.
func (m *GRPCClient) CreateUser(ctx context.Context, user *models.User) (*models.User, error) {
	if m.CreateUserFunc != nil {
		return m.CreateUserFunc(ctx, user)
	}
	return nil, nil
}
