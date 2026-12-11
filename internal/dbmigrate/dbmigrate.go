// Package dbmigrate applies the SQL migrations embedded in the binary
// (db/migrations) with golang-migrate. It keeps the golang-migrate file format
// and the schema_migrations table, so databases migrated with the migrate CLI
// keep working.
package dbmigrate

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"microservice-template/config"
	"microservice-template/db/migrations"
	"microservice-template/internal/repository"
	"microservice-template/pkg/logger"
)

// Migrator runs migrations against one database.
type Migrator struct {
	m *migrate.Migrate
}

// New opens the database from the repository config (host, credentials and
// ssl_mode TLS are handled exactly as in the repository module) and loads the
// embedded migrations. database.enabled is not checked: running the migrate
// command is the opt-in. Socket reads and writes use database.migrate_timeout
// instead of read_timeout/write_timeout (see migrationConfig). Close the
// Migrator when done.
func New(cfg *config.DatabaseConfig) (*Migrator, error) {
	return newFromConfig(cfg, migrations.FS)
}

func newFromConfig(cfg *config.DatabaseConfig, source fs.FS) (*Migrator, error) {
	if cfg == nil {
		return nil, errors.New("database config is missing")
	}
	db, err := repository.OpenSQLDB(migrationConfig(cfg))
	if err != nil {
		return nil, err
	}

	return NewWithDB(db, source)
}

// migrationConfig returns a copy of cfg whose read and write timeouts are
// database.migrate_timeout. The service's read_timeout (10s by default) bounds
// each socket read, so a migration statement running longer than that (an
// index build, a backfill) would fail with an i/o timeout and leave the
// database dirty. An empty migrate_timeout keeps the service timeouts.
func migrationConfig(cfg *config.DatabaseConfig) *config.DatabaseConfig {
	out := *cfg
	if cfg.MigrateTimeout != "" {
		out.ReadTimeout = cfg.MigrateTimeout
		out.WriteTimeout = cfg.MigrateTimeout
	}
	return &out
}

// NewWithDB uses an open database handle and a migration source FS (the root
// holds the *.sql files). It takes ownership of db: Close (or a failed
// NewWithDB) closes it.
func NewWithDB(db *sql.DB, source fs.FS) (*Migrator, error) {
	src, err := iofs.New(source, ".")
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("load migrations: %w", err)
	}

	drv, err := postgres.WithInstance(db, &postgres.Config{})
	if err != nil {
		_ = src.Close()
		_ = db.Close()
		return nil, fmt.Errorf("connect migration driver: %w", err)
	}

	m, err := migrate.NewWithInstance("iofs", src, "postgres", drv)
	if err != nil {
		_ = src.Close()
		_ = drv.Close()
		return nil, fmt.Errorf("init migrate: %w", err)
	}
	m.Log = migrateLogger{}

	return &Migrator{m: m}, nil
}

// Up applies all pending migrations. No pending migrations is not an error.
func (mg *Migrator) Up() error {
	if err := mg.m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate up: %w", err)
	}
	return nil
}

// Down rolls back the last n applied migrations.
func (mg *Migrator) Down(n int) error {
	if n < 1 {
		return fmt.Errorf("migrate down: n must be >= 1, got %d", n)
	}
	if err := mg.m.Steps(-n); err != nil {
		return fmt.Errorf("migrate down %d: %w", n, err)
	}
	return nil
}

// Force sets the version without running migrations (recovery from a dirty state).
func (mg *Migrator) Force(version int) error {
	if err := mg.m.Force(version); err != nil {
		return fmt.Errorf("migrate force %d: %w", version, err)
	}
	return nil
}

// Version returns the current version and dirty flag. A database without any
// applied migration returns version 0 and ok=false.
func (mg *Migrator) Version() (version uint, dirty, ok bool, err error) {
	version, dirty, err = mg.m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return 0, false, false, nil
	}
	if err != nil {
		return 0, false, false, fmt.Errorf("migrate version: %w", err)
	}
	return version, dirty, true, nil
}

// GracefulStop asks a running Up/Down to stop after the current migration.
func (mg *Migrator) GracefulStop() {
	select {
	case mg.m.GracefulStop <- true:
	default:
	}
}

// Close releases the migration source and the database connection.
func (mg *Migrator) Close() error {
	srcErr, dbErr := mg.m.Close() // the postgres driver closes the *sql.DB too
	return errors.Join(srcErr, dbErr)
}

// migrateLogger routes golang-migrate output to the application logger.
type migrateLogger struct{}

func (migrateLogger) Printf(format string, v ...any) {
	logger.Log().Info(strings.TrimSuffix(fmt.Sprintf(format, v...), "\n"))
}

func (migrateLogger) Verbose() bool { return false }
