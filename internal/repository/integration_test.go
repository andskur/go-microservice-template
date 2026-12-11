package repository

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"

	"microservice-template/internal/models"
)

// testDatabaseURLEnv names the env var holding a DSN of a migrated PostgreSQL
// database, e.g. postgres://dev:dev@localhost:5432/microservice_template_dev?sslmode=disable.
// Integration tests are skipped when it is unset.
const testDatabaseURLEnv = "TEST_DATABASE_URL"

// newIntegrationDB connects to TEST_DATABASE_URL or skips the test.
func newIntegrationDB(t *testing.T) *bun.DB {
	t.Helper()
	dsn := os.Getenv(testDatabaseURLEnv)
	if dsn == "" {
		t.Skipf("%s not set; skipping database integration test", testDatabaseURLEnv)
	}

	db := bun.NewDB(sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(dsn))), pgdialect.New(),
		bun.WithDiscardUnknownColumns())
	t.Cleanup(func() { _ = db.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pingDB(ctx, db); err != nil {
		t.Fatalf("connect to %s: %v", testDatabaseURLEnv, err)
	}
	return db
}

func TestIntegration_PostgresRepository_Users(t *testing.T) {
	db := newIntegrationDB(t)
	repo := NewPostgresRepository(db)

	email := "bun-it-" + uuid.Must(uuid.NewV4()).String() + "@example.com"
	t.Cleanup(func() {
		_, _ = db.NewDelete().Model((*models.User)(nil)).Where("email = ?", email).Exec(context.Background())
	})

	created := &models.User{Email: email, Name: "Bun Test", Status: models.UserDeleted}
	if err := repo.CreateUser(created); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if created.UUID.Version() != uuid.V7 {
		t.Fatalf("UUID version = %d, want 7", created.UUID.Version())
	}
	if created.Status != models.UserDeleted || created.CreatedAt.IsZero() {
		t.Fatalf("returned row not scanned back: %+v", created)
	}

	byEmail := &models.User{Email: email}
	if err := repo.UserBy(byEmail, Email); err != nil {
		t.Fatalf("UserBy(email): %v", err)
	}
	byUUID := &models.User{UUID: created.UUID}
	if err := repo.UserBy(byUUID, UserUUID); err != nil {
		t.Fatalf("UserBy(uuid): %v", err)
	}
	for _, got := range []*models.User{byEmail, byUUID} {
		if got.UUID != created.UUID || got.Name != "Bun Test" || got.Status != models.UserDeleted {
			t.Fatalf("unexpected user: %+v", got)
		}
		if !got.CreatedAt.Equal(created.CreatedAt) {
			t.Fatalf("CreatedAt = %v, want %v (timestamptz round trip)", got.CreatedAt, created.CreatedAt)
		}
	}

	// A scan without the status column must not fail in AfterScanRow.
	partial := &models.User{}
	err := db.NewSelect().Model(partial).Column("uuid", "email").
		Where("uuid = ?", created.UUID).Scan(context.Background())
	if err != nil || partial.UUID != created.UUID {
		t.Fatalf("partial select: user=%+v err=%v", partial, err)
	}

	if err := repo.CreateUser(&models.User{Email: email, Name: "Dup"}); err == nil {
		t.Fatal("expected unique violation for duplicate email")
	}

	missing := &models.User{Email: "missing-" + email}
	if err := repo.UserBy(missing, Email); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("UserBy(missing) error = %v, want sql.ErrNoRows", err)
	}
}
