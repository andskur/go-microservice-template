// Package redis implements the optional Redis client module.
package redis

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"microservice-template/config"
	"microservice-template/pkg/logger"
)

// healthCheckTimeout bounds HealthCheck when the caller's context has no deadline.
const healthCheckTimeout = 2 * time.Second

// Module implements module.Module for a Redis client.
// It owns the connection pool and exposes the client to other modules.
type Module struct {
	config *config.RedisConfig
	client *goredis.Client
}

// NewModule creates a new Redis module instance.
func NewModule(cfg *config.RedisConfig) *Module {
	return &Module{config: cfg}
}

// Name returns the module identifier.
func (m *Module) Name() string {
	return "redis"
}

// Init creates the client and verifies connectivity with PING.
// It is idempotent: a second call keeps the existing client.
func (m *Module) Init(ctx context.Context) error {
	if m.client != nil {
		return nil
	}

	opts, err := clientOptions(m.config)
	if err != nil {
		return fmt.Errorf("redis options: %w", err)
	}

	logger.Log().Infof("initializing %s module: %s (db %d, tls %t)",
		m.Name(), opts.Addr, opts.DB, opts.TLSConfig != nil)

	client := goredis.NewClient(opts)

	pingCtx, cancel := context.WithTimeout(ctx, opts.DialTimeout+opts.ReadTimeout)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		_ = client.Close()
		return fmt.Errorf("connect to redis at %s: %w", opts.Addr, err)
	}

	m.client = client
	logger.Log().Infof("%s module initialized successfully", m.Name())
	return nil
}

// Start is a no-op; the client is ready after Init.
func (m *Module) Start(_ context.Context) error {
	logger.Log().Infof("starting %s module", m.Name())
	return nil
}

// Stop closes the connection pool. It is safe to call more than once.
func (m *Module) Stop(_ context.Context) error {
	logger.Log().Infof("stopping %s module", m.Name())

	if m.client == nil {
		return nil
	}
	client := m.client
	m.client = nil
	if err := client.Close(); err != nil {
		return fmt.Errorf("close redis client: %w", err)
	}

	logger.Log().Info("redis connection closed")
	return nil
}

// HealthCheck verifies connectivity with PING.
func (m *Module) HealthCheck(ctx context.Context) error {
	if m.client == nil {
		return errors.New("redis not initialized")
	}

	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, healthCheckTimeout)
		defer cancel()
	}

	if err := m.client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("redis health check failed: %w", err)
	}
	return nil
}

// Client returns the Redis client (nil before Init or after Stop).
// It returns an untyped nil interface in that case, so callers can compare with nil.
func (m *Module) Client() goredis.UniversalClient {
	if m == nil || m.client == nil {
		return nil
	}
	return m.client
}

// clientOptions converts the config into go-redis options.
func clientOptions(cfg *config.RedisConfig) (*goredis.Options, error) {
	if cfg == nil {
		return nil, errors.New("redis config is required")
	}
	if cfg.Address == "" {
		return nil, errors.New("redis.address is required")
	}
	if cfg.DB < 0 {
		return nil, fmt.Errorf("redis.db must be >= 0, got %d", cfg.DB)
	}
	if cfg.PoolSize < 0 {
		return nil, fmt.Errorf("redis.pool_size must be >= 0, got %d", cfg.PoolSize)
	}
	if cfg.MinIdleConns < 0 {
		return nil, fmt.Errorf("redis.min_idle_conns must be >= 0, got %d", cfg.MinIdleConns)
	}

	dial, err := parseTimeout("redis.dial_timeout", cfg.DialTimeout, 5*time.Second)
	if err != nil {
		return nil, err
	}
	read, err := parseTimeout("redis.read_timeout", cfg.ReadTimeout, 3*time.Second)
	if err != nil {
		return nil, err
	}
	write, err := parseTimeout("redis.write_timeout", cfg.WriteTimeout, 3*time.Second)
	if err != nil {
		return nil, err
	}

	tlsConfig, err := tlsConfig(cfg.TLS, cfg.Address)
	if err != nil {
		return nil, err
	}

	return &goredis.Options{
		Addr:         cfg.Address,
		Username:     cfg.Username,
		Password:     cfg.Password,
		DB:           cfg.DB,
		PoolSize:     cfg.PoolSize,
		MinIdleConns: cfg.MinIdleConns,
		DialTimeout:  dial,
		ReadTimeout:  read,
		WriteTimeout: write,
		TLSConfig:    tlsConfig,
	}, nil
}

// parseTimeout parses a positive duration; empty uses def.
func parseTimeout(key, value string, def time.Duration) (time.Duration, error) {
	if value == "" {
		return def, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration, got %q", key, value)
	}
	return d, nil
}

// tlsConfig builds the TLS configuration; nil disables TLS.
// The server certificate is always verified (system roots or ca_file).
func tlsConfig(cfg *config.RedisTLSConfig, address string) (*tls.Config, error) {
	if cfg == nil || !cfg.Enabled {
		return nil, nil //nolint:nilnil // nil TLS config disables TLS in go-redis.
	}

	serverName := cfg.ServerName
	if serverName == "" {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("redis.address %q: %w", address, err)
		}
		serverName = host
	}

	tc := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName}

	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read redis.tls.ca_file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("redis.tls.ca_file %q contains no PEM certificates", cfg.CAFile)
		}
		tc.RootCAs = pool
	}

	return tc, nil
}
