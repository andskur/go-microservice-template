package repository

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"

	"microservice-template/internal/models"
	"microservice-template/pkg/logger"
)

// PostgresRepository is a PostgreSQL-based repository implementation using Bun.
type PostgresRepository struct {
	db bun.IDB
}

// NewPostgresRepository creates a new PostgreSQL repository instance.
// The db parameter is a *bun.DB (or a bun.Tx to run the repository inside a transaction).
func NewPostgresRepository(db bun.IDB) IRepository {
	return &PostgresRepository{db: db}
}

// CreateUser creates a new user in PostgreSQL database.
// The user's UUIDv7 key and timestamps are set by the model's BeforeAppendModel hook.
// Returns the created user with all fields populated.
func (r *PostgresRepository) CreateUser(user *models.User) error {
	// Log ids only: the email and name are personal data and never go to logs.
	logger.Log().Info("creating user")

	// TODO(#54): accept a context in IRepository methods to propagate request cancellation.
	ctx := context.Background()
	if _, err := r.db.NewInsert().Model(user).Returning("*").Exec(ctx); err != nil {
		return fmt.Errorf("insert user into db: %w", err)
	}

	logger.Log().Infof("user created successfully (UUID: %s)", user.UUID)
	return nil
}

// UserBy retrieves a user from PostgreSQL database using the specified getter.
// The user parameter should have the field(s) required by the getter pre-populated.
// A missing row is returned as a wrapped sql.ErrNoRows.
func (r *PostgresRepository) UserBy(user *models.User, getter UserGetter) error {
	logger.Log().Infof("fetching user by %s", getter.String())

	if err := getter.Validate(); err != nil {
		return err
	}

	query := r.db.NewSelect().Model(user)

	if err := getter.Get(query, user); err != nil {
		return fmt.Errorf("parse getter: %w", err)
	}

	if err := query.Scan(context.Background()); err != nil {
		return fmt.Errorf("get user from database by %s: %w", getter.String(), err)
	}

	logger.Log().Infof("user fetched successfully (UUID: %s)", user.UUID)
	return nil
}
