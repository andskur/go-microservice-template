package models

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/gofrs/uuid"
	"github.com/uptrace/bun"
)

// User represents a user in the system.
//
//nolint:govet // field alignment kept for readability and conventional ordering
type User struct {
	bun.BaseModel `bun:"table:users,alias:u"`

	UUID      uuid.UUID  `bun:"uuid,pk,type:uuid"`
	Status    UserStatus `bun:"-"`
	StatusSQL string     `bun:"status,notnull"`
	Email     string     `bun:"email,notnull,unique"`
	Name      string     `bun:"name,notnull"`
	CreatedAt time.Time  `bun:"created_at,notnull,nullzero,default:current_timestamp"`
	UpdatedAt time.Time  `bun:"updated_at,notnull,nullzero,default:current_timestamp"`
}

// Compile-time checks that User implements the Bun hooks it relies on.
var (
	_ bun.BeforeAppendModelHook = (*User)(nil)
	_ bun.AfterScanRowHook      = (*User)(nil)
)

// emailRegex is a basic email validation pattern.
var emailRegex = regexp.MustCompile(`^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`)

// Validate checks if the user has all required fields and valid data.
// Returns a ValidationError with field-specific context on failure.
//
// Validations performed:
//   - Email: required, valid format
//   - Name: required
//   - Status: valid enum value
//
// UUID and timestamps are not validated as they are managed by the repository/database.
func (u *User) Validate() error {
	if u.Email == "" {
		return newValidationError("email", "is required")
	}

	if !emailRegex.MatchString(u.Email) {
		return newValidationError("email", "invalid format")
	}

	if u.Name == "" {
		return newValidationError("name", "is required")
	}

	if u.Status < UserActive || u.Status >= userStatusUnsupported {
		return newValidationError("status", "invalid value")
	}

	return nil
}

// BeforeAppendModel is a Bun hook called before the model is rendered into a query.
// On INSERT it generates a UUIDv7 key when missing, sets timestamps and stores the
// status enum as a string; on UPDATE it refreshes the status string and UpdatedAt.
// Other query types are left untouched.
func (u *User) BeforeAppendModel(_ context.Context, query bun.Query) error {
	switch query.(type) {
	case *bun.InsertQuery:
		return u.prepareInsert(time.Now().UTC())
	case *bun.UpdateQuery:
		return u.prepareUpdate(time.Now().UTC())
	default:
		return nil
	}
}

// AfterScanRow is a Bun hook called after a row is scanned into the model.
// It converts the StatusSQL string back to the Status enum. When the query did not
// select the status column (e.g. Column("uuid", "email")), StatusSQL is empty and
// Status is left unchanged.
func (u *User) AfterScanRow(_ context.Context) error {
	if u.StatusSQL == "" {
		return nil
	}

	status, err := UserStatusFromString(u.StatusSQL)
	if err != nil {
		return fmt.Errorf("parse user status: %w", err)
	}

	u.Status = status

	return nil
}

// prepareInsert fills database-managed fields before an INSERT.
func (u *User) prepareInsert(now time.Time) error {
	if u.UUID == uuid.Nil {
		// UUIDv7 keys are time-ordered, which keeps primary key index inserts local.
		newUUID, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generate UUID: %w", err)
		}
		u.UUID = newUUID
	}

	if u.CreatedAt.IsZero() {
		u.CreatedAt = now
	}
	if u.UpdatedAt.IsZero() {
		u.UpdatedAt = u.CreatedAt
	}

	return u.syncStatusSQL()
}

// prepareUpdate refreshes database-managed fields before an UPDATE.
// The updated_at trigger sets the column as well; this keeps the struct in sync.
func (u *User) prepareUpdate(now time.Time) error {
	u.UpdatedAt = now
	return u.syncStatusSQL()
}

// syncStatusSQL stores the Status enum in its database string form.
func (u *User) syncStatusSQL() error {
	status := u.Status.String()
	if status == "" {
		return fmt.Errorf("invalid status value: %d", u.Status)
	}

	u.StatusSQL = status

	return nil
}
