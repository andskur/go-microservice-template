package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-pg/pg/v10"
	goredis "github.com/redis/go-redis/v9"

	"microservice-template/internal/models"
	"microservice-template/internal/repository"
	"microservice-template/pkg/logger"
)

// IService defines the business logic interface for domain operations.
// This service orchestrates repository operations and implements business rules.
type IService interface {
	// CreateUser creates a new user.
	CreateUser(ctx context.Context, user *models.User) error

	// GetUserByEmail retrieves a user by email address.
	GetUserByEmail(ctx context.Context, email string) (*models.User, error)
}

// Service implements IService interface.
type Service struct {
	repository repository.IRepository

	// redis is an optional Redis client (nil when redis.enabled=false).
	// Use it for caching, locks, etc.; always check for nil before use.
	redis goredis.UniversalClient

	// TODO: Add more dependencies as optional when implementing
	// Example:
	// sessions ISessions  // Session management (optional)
	// events   IEvents    // Event publishing (optional)
	//
	// All dependencies should be optional and service should
	// gracefully handle their absence. Check for nil before using.
}

// Option configures optional Service dependencies.
type Option func(*Service)

// WithRedis injects an optional Redis client. A nil client means Redis is
// not available and the service must work without it.
func WithRedis(client goredis.UniversalClient) Option {
	return func(s *Service) {
		s.redis = client
	}
}

// NewService creates a new service instance.
// Dependencies:
//   - repository: Required. Handles data persistence.
//   - opts: Optional dependencies (e.g. WithRedis).
func NewService(repository repository.IRepository, opts ...Option) IService {
	s := &Service{
		repository: repository,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateUser creates a new user in the system.
// TODO: Add validation, business rules, etc.
func (s *Service) CreateUser(_ context.Context, user *models.User) error {
	logger.Log().Info("creating user")

	if user == nil {
		return fmt.Errorf("%w: user is required", ErrInvalidInput)
	}

	// TODO: Validate user data (e.g., user.Validate())
	// TODO: Check for duplicates
	// TODO: Apply business rules

	if s.repository == nil {
		return fmt.Errorf("repository not available: %w", ErrRepositoryUnavailable)
	}

	if err := s.repository.CreateUser(user); err != nil {
		return fmt.Errorf("create user: %w", err)
	}

	// TODO: Publish user created event (when event system is added)
	// TODO: Send welcome email (when notification system is added)

	return nil
}

// GetUserByEmail retrieves a user by email address.
// TODO: Cache lookups in s.redis when it is set (see WithRedis).
func (s *Service) GetUserByEmail(_ context.Context, email string) (*models.User, error) {
	logger.Log().Infof("getting user by email: %s", email)

	if email == "" {
		return nil, fmt.Errorf("%w: email is required", ErrInvalidInput)
	}

	// TODO: Check cache first (s.redis, when not nil)

	if s.repository == nil {
		return nil, fmt.Errorf("repository not available: %w", ErrRepositoryUnavailable)
	}

	user := &models.User{Email: email}

	if err := s.repository.UserBy(user, repository.Email); err != nil {
		if errors.Is(err, pg.ErrNoRows) {
			return nil, fmt.Errorf("%w: user with email %s", ErrNotFound, email)
		}
		return nil, fmt.Errorf("get user by email: %w", err)
	}

	// TODO: Store in cache (s.redis, when not nil)

	return user, nil
}
