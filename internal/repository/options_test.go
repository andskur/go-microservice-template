package repository

import (
	"database/sql"
	"testing"

	"github.com/uptrace/bun/driver/pgdriver"

	"microservice-template/config"
)

func TestDriverOptions_AppliesSSLMode(t *testing.T) {
	base := config.DatabaseConfig{Host: "db.internal", Port: 5432, User: "dev", Name: "app", ConnMaxLifetime: 300}

	tests := []struct {
		mode       string
		wantTLS    bool
		wantVerify bool // host name verified by crypto/tls
		wantErr    bool
	}{
		{mode: "disable"},
		{mode: ""},
		{mode: "require", wantTLS: true},
		{mode: "verify-ca", wantTLS: true},
		{mode: "verify-full", wantTLS: true, wantVerify: true},
		{mode: "bogus", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			cfg := base
			cfg.SSLMode = tt.mode

			driverOpts, err := driverOptions(&cfg)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for ssl_mode %q", tt.mode)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			opts := pgdriver.NewConnector(driverOpts...).Config()
			if opts.Addr != "db.internal:5432" || opts.User != "dev" || opts.Database != "app" {
				t.Fatalf("unexpected connection settings: addr=%s user=%s db=%s", opts.Addr, opts.User, opts.Database)
			}
			if got := opts.TLSConfig != nil; got != tt.wantTLS {
				t.Fatalf("TLS enabled = %v, want %v", got, tt.wantTLS)
			}
			if tt.wantVerify && (opts.TLSConfig.InsecureSkipVerify || opts.TLSConfig.ServerName != "db.internal") {
				t.Fatalf("verify-full must verify host name, got %+v", opts.TLSConfig)
			}
			if tt.mode == "verify-ca" && opts.TLSConfig.VerifyConnection == nil {
				t.Fatalf("verify-ca must verify the certificate chain")
			}
		})
	}
}

func TestDriverOptions_RejectsInvalidConfig(t *testing.T) {
	valid := config.DatabaseConfig{Host: "localhost", Port: 5432, User: "dev", Name: "app"}

	tests := []struct {
		mutate func(*config.DatabaseConfig)
		name   string
	}{
		{name: "negative lifetime", mutate: func(c *config.DatabaseConfig) { c.ConnMaxLifetime = -1 }},
		{name: "empty host", mutate: func(c *config.DatabaseConfig) { c.Host = "" }},
		{name: "empty user", mutate: func(c *config.DatabaseConfig) { c.User = "" }},
		{name: "empty name", mutate: func(c *config.DatabaseConfig) { c.Name = "" }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid
			tt.mutate(&cfg)
			if _, err := driverOptions(&cfg); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestApplyPoolSettings(t *testing.T) {
	// sql.OpenDB does not connect, so no database is needed.
	db := sql.OpenDB(pgdriver.NewConnector())
	t.Cleanup(func() { _ = db.Close() })

	applyPoolSettings(db, &config.DatabaseConfig{MaxOpenConns: 7, MaxIdleConns: 3, ConnMaxLifetime: 300})

	if got := db.Stats().MaxOpenConnections; got != 7 {
		t.Fatalf("MaxOpenConnections = %d, want 7", got)
	}
}
