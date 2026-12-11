package dbmigrate

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gofrs/uuid"
	"github.com/uptrace/bun/driver/pgdriver"

	"microservice-template/config"
	"microservice-template/db/migrations"
)

var migrationName = regexp.MustCompile(`^(\d{6})_[a-z0-9_]+\.(up|down)\.sql$`)

// TestEmbeddedMigrations checks that the binary embeds db/migrations with an up
// and a down file for every version, numbered 1..N without gaps.
func TestEmbeddedMigrations(t *testing.T) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}

	files := map[string]map[string]bool{}
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			t.Fatalf("unexpected embedded file %q", e.Name())
		}
		if files[m[1]] == nil {
			files[m[1]] = map[string]bool{}
		}
		files[m[1]][m[2]] = true
	}
	if len(files) == 0 {
		t.Fatal("no migrations embedded")
	}
	for i := 1; i <= len(files); i++ {
		v := fmt.Sprintf("%06d", i)
		if !files[v]["up"] || !files[v]["down"] {
			t.Errorf("migration %s: want both up and down files, got %v", v, files[v])
		}
	}
}

// TestNoPgvectorByDefault guards the opt-in rule: no template migration creates
// the pgvector extension (see docs/examples/pgvector). A service that opts in to
// pgvector deletes this test together with copying the example migration.
func TestNoPgvectorByDefault(t *testing.T) {
	err := fs.WalkDir(migrations.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(migrations.FS, path)
		if err != nil {
			return err
		}
		sql := strings.ToLower(string(body))
		if strings.Contains(sql, "create extension") && strings.Contains(sql, "vector") {
			t.Errorf("%s creates the pgvector extension; pgvector must be opt-in", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNew_InvalidConfig(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("expected error for nil config")
	}
	cfg := &config.DatabaseConfig{Host: "localhost", Port: 5432, User: "u", Name: "db", SSLMode: "bogus"}
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "ssl_mode") {
		t.Fatalf("expected ssl_mode error, got %v", err)
	}
}

// newScratchDB creates an empty database next to TEST_DATABASE_URL (the
// repository integration tests use the same variable) and drops it after the
// test. The test login needs the CREATEDB privilege, as the compose "dev" user has.
func newScratchDB(t *testing.T) *sql.DB {
	t.Helper()
	return sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(newScratchDSN(t))))
}

// newScratchDSN is newScratchDB, returning the scratch database's URL.
func newScratchDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping migration integration test")
	}

	admin := sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(dsn)))
	t.Cleanup(func() { _ = admin.Close() })

	name := "migrate_it_" + strings.ReplaceAll(uuid.Must(uuid.NewV4()).String(), "-", "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	u.Path = "/" + name
	return u.String()
}

func TestIntegration_EmbeddedMigrations_UpDownVersion(t *testing.T) {
	db := newScratchDB(t)
	// A second handle for assertions: the Migrator owns and closes db.
	check := newCheckDB(t, db)

	m, err := NewWithDB(db, migrations.FS)
	if err != nil {
		t.Fatalf("NewWithDB: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })

	assertVersion := func(want uint, wantOK bool) {
		t.Helper()
		v, dirty, ok, err := m.Version()
		if err != nil {
			t.Fatalf("Version: %v", err)
		}
		if v != want || ok != wantOK || dirty {
			t.Fatalf("version = %d (ok=%v dirty=%v), want %d (ok=%v)", v, ok, dirty, want, wantOK)
		}
	}

	latest := uint(countVersions(t))

	assertVersion(0, false)

	if err := m.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	assertVersion(latest, true)
	if !tableExists(t, check, "users") {
		t.Fatal("users table missing after up")
	}
	if tableExists(t, check, "documents") {
		t.Fatal("documents table must not exist by default (pgvector is opt-in)")
	}

	// Up again is a no-op.
	if err := m.Up(); err != nil {
		t.Fatalf("second Up: %v", err)
	}
	assertVersion(latest, true)

	if err := m.Down(int(latest) - 1); err != nil {
		t.Fatalf("Down(%d): %v", latest-1, err)
	}
	assertVersion(1, true)
	if tableExists(t, check, "users") {
		t.Fatal("users table still present after down")
	}

	if err := m.Down(0); err == nil {
		t.Fatal("Down(0) must fail")
	}

	if err := m.Up(); err != nil {
		t.Fatalf("Up after down: %v", err)
	}
	assertVersion(latest, true)
}

// newCheckDB opens a second connection pool to the same database as db.
func newCheckDB(t *testing.T, db *sql.DB) *sql.DB {
	t.Helper()
	var name string
	if err := db.QueryRowContext(context.Background(), "SELECT current_database()").Scan(&name); err != nil {
		t.Fatalf("current_database: %v", err)
	}
	u, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	check := sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(u.String())))
	// Closed before the scratch database is dropped (cleanups run in reverse order).
	t.Cleanup(func() { _ = check.Close() })
	return check
}

func tableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var exists bool
	if err := db.QueryRowContext(context.Background(), "SELECT to_regclass($1) IS NOT NULL", name).Scan(&exists); err != nil {
		t.Fatalf("check table %s: %v", name, err)
	}
	return exists
}

func countVersions(t *testing.T) int {
	t.Helper()
	ups, err := fs.Glob(migrations.FS, "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	return len(ups)
}

func TestMigrationConfig(t *testing.T) {
	cfg := &config.DatabaseConfig{ReadTimeout: "10s", WriteTimeout: "5s", MigrateTimeout: "15m", Host: "db"}
	got := migrationConfig(cfg)
	if got.ReadTimeout != "15m" || got.WriteTimeout != "15m" || got.Host != "db" {
		t.Fatalf("migrationConfig = %+v, want read/write 15m and the rest unchanged", got)
	}
	if cfg.ReadTimeout != "10s" || cfg.WriteTimeout != "5s" {
		t.Fatalf("migrationConfig changed the service config: %+v", cfg)
	}

	cfg.MigrateTimeout = ""
	if got := migrationConfig(cfg); got.ReadTimeout != "10s" || got.WriteTimeout != "5s" {
		t.Fatalf("empty migrate_timeout must keep the service timeouts, got %+v", got)
	}
}

// A migration that runs longer than the service read_timeout must still apply:
// migrate uses database.migrate_timeout for socket reads.
func TestIntegration_SlowMigrationOutlivesReadTimeout(t *testing.T) {
	u, err := url.Parse(newScratchDSN(t))
	if err != nil {
		t.Fatalf("parse scratch DSN: %v", err)
	}
	port, _ := strconv.Atoi(u.Port())
	if port == 0 {
		port = 5432
	}
	password, _ := u.User.Password()
	cfg := &config.DatabaseConfig{
		Host:           u.Hostname(),
		Port:           port,
		User:           u.User.Username(),
		Password:       password,
		Name:           strings.TrimPrefix(u.Path, "/"),
		SSLMode:        u.Query().Get("sslmode"),
		ReadTimeout:    "1s",
		WriteTimeout:   "1s",
		MigrateTimeout: "30s",
		MaxOpenConns:   2,
		MaxIdleConns:   1,
	}
	source := fstest.MapFS{
		"1_slow.up.sql":   {Data: []byte("SELECT pg_sleep(3);")},
		"1_slow.down.sql": {Data: []byte("SELECT 1;")},
	}

	m, err := newFromConfig(cfg, source)
	if err != nil {
		t.Fatalf("newFromConfig: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })

	if err := m.Up(); err != nil {
		t.Fatalf("Up with a 3s migration and a 1s read_timeout: %v", err)
	}
	v, dirty, ok, err := m.Version()
	if err != nil || !ok || dirty || v != 1 {
		t.Fatalf("version = %d (ok=%v dirty=%v err=%v), want 1 clean", v, ok, dirty, err)
	}
}
