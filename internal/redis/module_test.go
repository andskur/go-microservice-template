package redis

import (
	"context"
	"encoding/pem"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"microservice-template/config"
)

func testConfig(addr string) *config.RedisConfig {
	return &config.RedisConfig{
		Enabled:        true,
		RequireOnStart: true,
		Address:        addr,
		DialTimeout:    "1s",
		ReadTimeout:    "1s",
		WriteTimeout:   "1s",
	}
}

func TestModule_Lifecycle(t *testing.T) {
	ctx := context.Background()
	srv := miniredis.RunT(t)

	mod := NewModule(testConfig(srv.Addr()))
	if got := mod.Name(); got != "redis" {
		t.Fatalf("Name() = %q, want redis", got)
	}
	if mod.Client() != nil {
		t.Fatal("Client() before Init should be nil")
	}

	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	client := mod.Client()
	if client == nil {
		t.Fatal("Client() after Init is nil")
	}
	if err := mod.Init(ctx); err != nil {
		t.Fatalf("second Init: %v", err)
	}
	if mod.Client() != client {
		t.Fatal("Init is not idempotent: client replaced")
	}

	if err := mod.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := mod.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	if err := mod.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	if err := client.Set(ctx, "k", "v", 0).Err(); err != nil {
		t.Fatalf("SET: %v", err)
	}
	srv.CheckGet(t, "k", "v")

	if err := mod.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := mod.Stop(ctx); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	if mod.Client() != nil {
		t.Fatal("Client() after Stop should be nil")
	}
	if err := mod.HealthCheck(ctx); err == nil {
		t.Fatal("HealthCheck after Stop should fail")
	}
	if err := mod.Ping(ctx); err == nil {
		t.Fatal("Ping after Stop should fail")
	}
}

// A Redis outage must not fail readiness: HealthCheck reflects the module's
// own state, Ping reports reachability.
func TestModule_HealthCheckIgnoresServerOutage(t *testing.T) {
	ctx := context.Background()
	srv := miniredis.RunT(t)

	mod := NewModule(testConfig(srv.Addr()))
	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Stop(ctx) })

	srv.Close()

	if err := mod.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck should pass while redis is down: %v", err)
	}
	if err := mod.Ping(ctx); err == nil {
		t.Fatal("Ping should fail when redis is down")
	}
}

// startSilentListener accepts TCP connections and never replies, like a stuck server.
func startSilentListener(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var (
		mu    sync.Mutex
		conns []net.Conn
	)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	return ln.Addr().String()
}

func TestModule_ContextDeadlineBoundsCalls(t *testing.T) {
	addr := startSilentListener(t)
	cfg := testConfig(addr)
	cfg.RequireOnStart = false
	cfg.ReadTimeout = "10s" // far above the deadlines below
	cfg.WriteTimeout = "10s"
	mod := NewModule(cfg)

	// Init's PING is bounded by the caller context, not by read_timeout.
	initCtx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := mod.Init(initCtx); err != nil {
		t.Fatalf("Init with require_on_start=false: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Init took %v, want about 300ms", elapsed)
	}
	t.Cleanup(func() { _ = mod.Stop(context.Background()) })

	tests := []struct {
		call func(ctx context.Context) error
		name string
		ctx  time.Duration // 0 = no caller deadline
		max  time.Duration
	}{
		{name: "GET with 300ms ctx", ctx: 300 * time.Millisecond, max: 1500 * time.Millisecond,
			call: func(ctx context.Context) error { return mod.Client().Get(ctx, "k").Err() }},
		{name: "Ping without deadline uses 2s", max: 3500 * time.Millisecond, call: mod.Ping},
		{name: "HealthCheck does no I/O", max: 100 * time.Millisecond, call: mod.HealthCheck},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			if tt.ctx > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tt.ctx)
				defer cancel()
			}
			start := time.Now()
			err := tt.call(ctx)
			elapsed := time.Since(start)
			if elapsed > tt.max {
				t.Fatalf("call took %v, want <= %v (err %v)", elapsed, tt.max, err)
			}
			if tt.name != "HealthCheck does no I/O" && err == nil {
				t.Fatal("expected timeout error from silent server")
			}
			if tt.name == "HealthCheck does no I/O" && err != nil {
				t.Fatalf("HealthCheck: %v", err)
			}
		})
	}
}

func TestModule_InitWhenUnreachable(t *testing.T) {
	srv := miniredis.RunT(t)
	addr := srv.Addr()
	srv.Close()

	tests := []struct {
		name           string
		requireOnStart bool
		wantErr        bool
	}{
		{name: "require_on_start=true fails", requireOnStart: true, wantErr: true},
		{name: "require_on_start=false starts", requireOnStart: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(addr)
			cfg.RequireOnStart = tt.requireOnStart
			mod := NewModule(cfg)
			t.Cleanup(func() { _ = mod.Stop(context.Background()) })

			err := mod.Init(context.Background())
			if (err != nil) != tt.wantErr {
				t.Fatalf("Init error = %v, wantErr %v", err, tt.wantErr)
			}
			if (mod.Client() != nil) == tt.wantErr {
				t.Fatalf("Client() = %v after Init (wantErr %v)", mod.Client(), tt.wantErr)
			}
			if !tt.wantErr {
				if err := mod.HealthCheck(context.Background()); err != nil {
					t.Fatalf("HealthCheck: %v", err)
				}
			}
		})
	}
}

func TestModule_StopConcurrentWithHealthCheck(t *testing.T) {
	ctx := context.Background()
	srv := miniredis.RunT(t)
	mod := NewModule(testConfig(srv.Addr()))
	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				_ = mod.HealthCheck(ctx)
				_ = mod.Client()
			}
		}()
	}
	if err := mod.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	wg.Wait()
}

func TestModule_InitAuth(t *testing.T) {
	srv := miniredis.RunT(t)
	srv.RequireUserAuth("app", "secret")

	tests := []struct {
		name     string
		password string
		wantErr  bool
	}{
		{name: "valid credentials", password: "secret"},
		{name: "wrong password", password: "nope", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(srv.Addr())
			cfg.Username = "app"
			cfg.Password = tt.password

			mod := NewModule(cfg)
			err := mod.Init(context.Background())
			t.Cleanup(func() { _ = mod.Stop(context.Background()) })
			if (err != nil) != tt.wantErr {
				t.Fatalf("Init error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestModule_TLS(t *testing.T) {
	// httptest provides a self-signed certificate for 127.0.0.1 / example.com.
	https := httptest.NewUnstartedServer(nil)
	https.StartTLS()
	t.Cleanup(https.Close)

	srv, err := miniredis.RunTLS(https.TLS)
	if err != nil {
		t.Fatalf("start TLS miniredis: %v", err)
	}
	t.Cleanup(srv.Close)

	caFile := filepath.Join(t.TempDir(), "ca.pem")
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: https.Certificate().Raw})
	if err := os.WriteFile(caFile, caPEM, 0o600); err != nil {
		t.Fatalf("write CA: %v", err)
	}

	tests := []struct {
		tls     *config.RedisTLSConfig
		name    string
		wantErr bool
	}{
		{name: "trusted CA", tls: &config.RedisTLSConfig{Enabled: true, CAFile: caFile}},
		{name: "untrusted (system roots)", tls: &config.RedisTLSConfig{Enabled: true}, wantErr: true},
		{
			name:    "server name mismatch",
			tls:     &config.RedisTLSConfig{Enabled: true, CAFile: caFile, ServerName: "other.test"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(srv.Addr())
			cfg.TLS = tt.tls

			mod := NewModule(cfg)
			err := mod.Init(context.Background())
			t.Cleanup(func() { _ = mod.Stop(context.Background()) })
			if (err != nil) != tt.wantErr {
				t.Fatalf("Init error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestClientOptions(t *testing.T) {
	dir := t.TempDir()
	badPEM := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(badPEM, []byte("not a cert"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		mutate  func(c *config.RedisConfig)
		wantErr string
	}{
		{name: "valid", mutate: func(_ *config.RedisConfig) {}},
		{name: "empty timeouts use defaults", mutate: func(c *config.RedisConfig) {
			c.DialTimeout, c.ReadTimeout, c.WriteTimeout = "", "", ""
		}},
		{name: "missing address", mutate: func(c *config.RedisConfig) { c.Address = "" }, wantErr: "address"},
		{name: "negative db", mutate: func(c *config.RedisConfig) { c.DB = -1 }, wantErr: "redis.db"},
		{name: "negative pool", mutate: func(c *config.RedisConfig) { c.PoolSize = -1 }, wantErr: "pool_size"},
		{name: "negative idle", mutate: func(c *config.RedisConfig) { c.MinIdleConns = -1 }, wantErr: "min_idle"},
		{name: "bad dial timeout", mutate: func(c *config.RedisConfig) { c.DialTimeout = "x" }, wantErr: "dial_timeout"},
		{name: "zero read timeout", mutate: func(c *config.RedisConfig) { c.ReadTimeout = "0s" }, wantErr: "read_timeout"},
		{name: "bad write timeout", mutate: func(c *config.RedisConfig) { c.WriteTimeout = "-1s" }, wantErr: "write_timeout"},
		{name: "tls missing CA file", mutate: func(c *config.RedisConfig) {
			c.TLS = &config.RedisTLSConfig{Enabled: true, CAFile: filepath.Join(dir, "missing.pem")}
		}, wantErr: "ca_file"},
		{name: "tls invalid CA file", mutate: func(c *config.RedisConfig) {
			c.TLS = &config.RedisTLSConfig{Enabled: true, CAFile: badPEM}
		}, wantErr: "no PEM"},
		{name: "tls address without port", mutate: func(c *config.RedisConfig) {
			c.Address = "redis"
			c.TLS = &config.RedisTLSConfig{Enabled: true}
		}, wantErr: "redis.address"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig("localhost:6379")
			tt.mutate(cfg)

			opts, err := clientOptions(cfg)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if opts.DialTimeout <= 0 || opts.ReadTimeout <= 0 || opts.WriteTimeout <= 0 {
				t.Fatalf("timeouts not set: %+v", opts)
			}
			if !opts.ContextTimeoutEnabled {
				t.Fatal("ContextTimeoutEnabled must be true so caller deadlines bound socket I/O")
			}
		})
	}
}

func TestClientOptions_TLSServerName(t *testing.T) {
	cfg := testConfig("cache.internal:6380")
	cfg.TLS = &config.RedisTLSConfig{Enabled: true}

	opts, err := clientOptions(cfg)
	if err != nil {
		t.Fatalf("clientOptions: %v", err)
	}
	if opts.TLSConfig == nil || opts.TLSConfig.ServerName != "cache.internal" {
		t.Fatalf("TLS ServerName = %v, want cache.internal", opts.TLSConfig)
	}

	cfg.TLS.Enabled = false
	if opts, _ = clientOptions(cfg); opts.TLSConfig != nil {
		t.Fatal("TLS disabled should yield nil TLSConfig")
	}
}

func TestClientOptions_NilConfig(t *testing.T) {
	if _, err := clientOptions(nil); err == nil {
		t.Fatal("expected error for nil config")
	}
}
