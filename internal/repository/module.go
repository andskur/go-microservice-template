package repository

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"

	"microservice-template/config"
	"microservice-template/pkg/logger"
)

// Module implements module.Module interface for repository layer.
// It manages database connection lifecycle and provides repository instances.
type Module struct {
	config *config.DatabaseConfig
	db     *bun.DB
	repo   IRepository
}

// NewModule creates a new repository module instance.
func NewModule(cfg *config.DatabaseConfig) *Module {
	return &Module{
		config: cfg,
	}
}

// Name returns the module identifier.
func (m *Module) Name() string {
	return "repository"
}

// Init initializes the repository module and establishes database connection.
func (m *Module) Init(ctx context.Context) error {
	logger.Log().Infof("initializing %s module with driver: %s on %s:%d (database %s, sslmode %s)",
		m.Name(), m.config.Driver, m.config.Host, m.config.Port, m.config.Name, m.config.SSLMode)

	if m.db != nil {
		return nil // already initialized
	}

	sqldb, err := OpenSQLDB(m.config)
	if err != nil {
		return err
	}

	// Unknown columns are ignored on scan, so adding a column before deploying
	// the matching struct field does not break reads.
	db := bun.NewDB(sqldb, pgdialect.New(), bun.WithDiscardUnknownColumns())

	if err := pingDB(ctx, db); err != nil {
		_ = db.Close() // the connection error is the one worth returning.
		return fmt.Errorf("failed to connect to database: %w", err)
	}

	m.db = db
	m.repo = NewPostgresRepository(db)

	logger.Log().Infof("%s module initialized successfully", m.Name())
	return nil
}

// OpenSQLDB opens a database/sql handle on the Bun pgdriver with the same
// connection, TLS (ssl_mode) and pool settings as the repository module.
// The migrate command uses it, so migrations and the service share one config.
// It does not connect; the first query does.
func OpenSQLDB(cfg *config.DatabaseConfig) (*sql.DB, error) {
	opts, err := driverOptions(cfg)
	if err != nil {
		return nil, fmt.Errorf("database options: %w", err)
	}

	sqldb := sql.OpenDB(pgdriver.NewConnector(opts...))
	applyPoolSettings(sqldb, cfg)
	return sqldb, nil
}

// driverOptions converts the database config into Bun pgdriver connector options.
// TLS is always set explicitly because pgdriver otherwise defaults to TLS without
// certificate verification.
func driverOptions(cfg *config.DatabaseConfig) ([]pgdriver.Option, error) {
	rootCAs, err := loadRootCAs(cfg.SSLRootCert)
	if err != nil {
		return nil, err
	}
	tlsConfig, err := tlsConfigForSSLMode(cfg.SSLMode, cfg.Host, rootCAs)
	if err != nil {
		return nil, err
	}

	if cfg.ConnMaxLifetime < 0 {
		return nil, fmt.Errorf("conn_max_lifetime must be >= 0 seconds, got %d", cfg.ConnMaxLifetime)
	}
	// pgdriver panics on empty values, so validate them here and return errors instead.
	if cfg.Host == "" || cfg.User == "" || cfg.Name == "" {
		return nil, errors.New("database host, user and name are required")
	}

	opts := []pgdriver.Option{
		pgdriver.WithAddr(net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))),
		pgdriver.WithUser(cfg.User),
		pgdriver.WithPassword(cfg.Password),
		pgdriver.WithDatabase(cfg.Name),
		pgdriver.WithTLSConfig(tlsConfig),
	}

	timeouts := []struct {
		apply func(time.Duration) pgdriver.Option
		key   string
		value string
	}{
		{key: "dial_timeout", value: cfg.DialTimeout, apply: pgdriver.WithDialTimeout},
		{key: "read_timeout", value: cfg.ReadTimeout, apply: pgdriver.WithReadTimeout},
		{key: "write_timeout", value: cfg.WriteTimeout, apply: pgdriver.WithWriteTimeout},
	}
	for _, t := range timeouts {
		if t.value == "" {
			continue // keep the pgdriver default
		}
		d, err := time.ParseDuration(t.value)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("%s must be a positive duration (e.g. \"5s\"), got %q", t.key, t.value)
		}
		opts = append(opts, t.apply(d))
	}

	return opts, nil
}

// loadRootCAs reads a PEM CA bundle (database.ssl_root_cert). An empty path
// returns nil, which means the system roots are used.
func loadRootCAs(path string) (*x509.CertPool, error) {
	if path == "" {
		return nil, nil //nolint:nilnil // nil pool selects the system roots.
	}
	pem, err := os.ReadFile(path) //nolint:gosec // path comes from operator config, not user input.
	if err != nil {
		return nil, fmt.Errorf("read ssl_root_cert: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("ssl_root_cert %s: no PEM certificates found", path)
	}
	return pool, nil
}

// applyPoolSettings configures the database/sql connection pool.
func applyPoolSettings(db *sql.DB, cfg *config.DatabaseConfig) {
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(time.Duration(cfg.ConnMaxLifetime) * time.Second) // 0 = connections are not recycled
}

// tlsConfigForSSLMode maps libpq-style sslmode values to a TLS configuration.
// Supported: disable, require (encrypt, no certificate verification),
// verify-ca (verify the chain, not the host name) and verify-full.
// rootCAs (database.ssl_root_cert) replaces the system roots for verify-ca and
// verify-full; it is rejected for the other modes, which do not verify anything.
func tlsConfigForSSLMode(mode, host string, rootCAs *x509.CertPool) (*tls.Config, error) {
	switch mode {
	case "", "disable", "require":
		if rootCAs != nil {
			return nil, fmt.Errorf("ssl_root_cert requires ssl_mode verify-ca or verify-full, got %q", mode)
		}
	}

	switch mode {
	case "", "disable":
		return nil, nil //nolint:nilnil // nil TLS config disables TLS in pgdriver.
	case "require":
		return &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, //nolint:gosec // sslmode=require encrypts without verifying the server, as in libpq.
		}, nil
	case "verify-ca":
		return &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, //nolint:gosec // chain is verified in VerifyConnection; only the host name check is skipped.
			VerifyConnection:   verifyChainOnly(rootCAs),
		}, nil
	case "verify-full":
		return &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: rootCAs}, nil
	default:
		return nil, fmt.Errorf("unsupported ssl_mode %q (use disable, require, verify-ca or verify-full)", mode)
	}
}

// verifyChainOnly returns a check that verifies the server certificate chain against
// roots (nil = system roots) without checking the host name (libpq sslmode=verify-ca).
func verifyChainOnly(roots *x509.CertPool) func(tls.ConnectionState) error {
	return func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("server presented no certificate")
		}
		intermediates := x509.NewCertPool()
		for _, cert := range cs.PeerCertificates[1:] {
			intermediates.AddCert(cert)
		}
		opts := x509.VerifyOptions{Roots: roots, Intermediates: intermediates}
		if _, err := cs.PeerCertificates[0].Verify(opts); err != nil {
			return fmt.Errorf("verify server certificate: %w", err)
		}
		return nil
	}
}

// Start begins module operation (no-op for repository).
func (m *Module) Start(_ context.Context) error {
	logger.Log().Infof("starting %s module", m.Name())
	return nil
}

// Stop gracefully shuts down the module and closes database connection.
func (m *Module) Stop(_ context.Context) error {
	logger.Log().Infof("stopping %s module", m.Name())

	if m.db != nil {
		err := m.db.Close()
		m.db = nil
		if err != nil {
			return fmt.Errorf("close database connection: %w", err)
		}
		logger.Log().Info("database connection closed")
	}

	return nil
}

// HealthCheck verifies database connectivity.
func (m *Module) HealthCheck(ctx context.Context) error {
	if m.db == nil {
		return fmt.Errorf("database not initialized")
	}

	return pingDB(ctx, m.db)
}

// pingDB runs SELECT 1 to verify the database is reachable.
func pingDB(ctx context.Context, db bun.IDB) error {
	if _, err := db.ExecContext(ctx, "SELECT 1"); err != nil {
		return fmt.Errorf("database health check failed: %w", err)
	}
	return nil
}

// SQLDB returns the underlying database/sql handle (for pool stats metrics),
// or nil before Init.
func (m *Module) SQLDB() *sql.DB {
	if m.db == nil {
		return nil
	}
	return m.db.DB
}

// Repository returns the repository instance.
// This is used by other parts of the application (e.g., Service layer).
func (m *Module) Repository() IRepository {
	return m.repo
}
