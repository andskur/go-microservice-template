package grpcclient

import (
	"context"
	"fmt"
	"strings"

	"github.com/gofrs/uuid"
	"google.golang.org/grpc"

	proto "microservice-template/api/proto/userservice"
	"microservice-template/config"
	"microservice-template/internal/models"
	"microservice-template/pkg/userservice"
)

// UsersClientName is the client name the bundled HTTP example looks up
// (`grpc_clients.users.*`; also what the deprecated `grpc_client` maps to).
const UsersClientName = config.LegacyGRPCClientName

// UserClient is the example domain client for the user service: it calls the
// peer through pkg/userservice (proto types) and converts to internal/models.
type UserClient struct {
	client userservice.IUserServiceClient
}

// NewUserClient creates a UserClient on a named client's connection. It has
// the shape Client expects:
//
//	users, err := grpcclient.Client(clients, grpcclient.UsersClientName, grpcclient.NewUserClient)
func NewUserClient(conn grpc.ClientConnInterface) *UserClient {
	// Timeout 0: the named client's connection already applies its timeout.
	return &UserClient{client: userservice.NewFromConn(conn, 0)}
}

// GetUserByEmail retrieves a user from external service by email.
// Converts proto User to domain User.
func (c *UserClient) GetUserByEmail(ctx context.Context, email string) (*models.User, error) {
	pbUser, err := c.client.UserByEmail(ctx, email)
	if err != nil {
		return nil, mapError(err)
	}

	return UserFromProto(pbUser)
}

// GetUserByUUID retrieves a user from external service by UUID.
// Converts proto User to domain User.
func (c *UserClient) GetUserByUUID(ctx context.Context, userUUID uuid.UUID) (*models.User, error) {
	pbUser, err := c.client.UserByUUID(ctx, userUUID.Bytes())
	if err != nil {
		return nil, mapError(err)
	}

	return UserFromProto(pbUser)
}

// CreateUser creates a user in external service.
// Converts domain User to proto and back.
func (c *UserClient) CreateUser(ctx context.Context, user *models.User) (*models.User, error) {
	req := &proto.CreateUserRequest{
		Email: user.Email,
		Name:  user.Name,
	}

	pbUser, err := c.client.CreateUser(ctx, req)
	if err != nil {
		return nil, mapError(err)
	}

	return UserFromProto(pbUser)
}

// mapError maps gRPC client errors to standardized errors.
// Returns error with appropriate categorization for HTTP layer.
func mapError(err error) error {
	if err == nil {
		return nil
	}

	errStr := err.Error()

	// Check for gRPC status codes in error message
	if strings.Contains(errStr, "not found") || strings.Contains(errStr, "NotFound") {
		return fmt.Errorf("user not found: %w", err)
	}

	if strings.Contains(errStr, "invalid argument") || strings.Contains(errStr, "InvalidArgument") {
		return fmt.Errorf("invalid input: %w", err)
	}

	if strings.Contains(errStr, "unavailable") || strings.Contains(errStr, "Unavailable") {
		return fmt.Errorf("service unavailable: %w", err)
	}

	if strings.Contains(errStr, "deadline") || strings.Contains(errStr, "DeadlineExceeded") {
		return fmt.Errorf("request timeout: %w", err)
	}

	return err
}
