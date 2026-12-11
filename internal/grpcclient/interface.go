package grpcclient

import (
	"context"

	"github.com/gofrs/uuid"

	"microservice-template/internal/models"
)

// IClient is the domain-level interface of the bundled user service client
// (the example peer). Handlers depend on it rather than on the concrete
// UserClient, so they can be tested with mock.GRPCClient.
//
// Connection lifecycle (Init/Start/Stop/HealthCheck) belongs to the named
// client Module, not to this interface.
type IClient interface {
	GetUserByEmail(ctx context.Context, email string) (*models.User, error)
	GetUserByUUID(ctx context.Context, userUUID uuid.UUID) (*models.User, error)
	CreateUser(ctx context.Context, user *models.User) (*models.User, error)
}

// Ensure UserClient implements IClient interface.
var _ IClient = (*UserClient)(nil)
