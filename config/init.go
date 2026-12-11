// Package config defines application configuration defaults and schema.
package config

import (
	"strings"

	"github.com/spf13/viper"
)

// init initialize default config params.
//
//nolint:gochecknoinits // configuration defaults are registered at package load.
func init() {
	setDefaults()
}

// setDefaults exposes default registration for testing.
// Keep defaults centralized here so tests can reset viper and reapply them.
func setDefaults() {
	// Core application defaults
	viper.SetDefault("env", "prod")

	// Logger defaults: human-readable text locally; set log.format=json for log shippers
	viper.SetDefault("log.format", "text")
	viper.SetDefault("log.level", "info")

	// Tracing (OpenTelemetry) defaults: off; OTLP/gRPC to a local collector
	viper.SetDefault("tracing.enabled", false)
	viper.SetDefault("tracing.endpoint", "localhost:4317") // use 4318 with protocol=http
	viper.SetDefault("tracing.protocol", "grpc")
	viper.SetDefault("tracing.insecure", true) // plaintext, typical for an in-cluster/sidecar collector
	viper.SetDefault("tracing.sample_ratio", 1.0)
	viper.SetDefault("tracing.public_endpoint", false) // true on internet-facing edges (gateway)

	// Database/Repository module defaults
	viper.SetDefault("database.enabled", false)
	viper.SetDefault("database.driver", "postgres")
	viper.SetDefault("database.host", "localhost")
	viper.SetDefault("database.port", 5432)
	viper.SetDefault("database.ssl_mode", "disable")
	viper.SetDefault("database.ssl_root_cert", "") // PEM CA bundle for verify-ca/verify-full; empty = system roots
	viper.SetDefault("database.dial_timeout", "5s")
	viper.SetDefault("database.read_timeout", "10s")
	viper.SetDefault("database.write_timeout", "5s")
	// migrate replaces read/write_timeout with this, so a slow migration (index
	// build, backfill) is not cut off at 10s and left dirty. Keep it below the
	// deploy Job's activeDeadlineSeconds.
	viper.SetDefault("database.migrate_timeout", "15m")
	viper.SetDefault("database.max_open_conns", 25)
	viper.SetDefault("database.max_idle_conns", 5)
	viper.SetDefault("database.conn_max_lifetime", 300)
	viper.SetDefault("database.user", "dev")
	viper.SetDefault("database.password", "dev")
	viper.SetDefault("database.name", "microservice_template_dev")

	// gRPC module defaults
	viper.SetDefault("grpc.enabled", false)
	viper.SetDefault("grpc.host", "0.0.0.0")
	viper.SetDefault("grpc.port", 9090)
	viper.SetDefault("grpc.timeout", "30s")
	viper.SetDefault("grpc.max_send_msg_size", 60*1024*1024)
	viper.SetDefault("grpc.max_recv_msg_size", 60*1024*1024)
	viper.SetDefault("grpc.num_stream_workers", 0)
	setTLSDefaults("grpc.tls", grpcServerTLSDefaults)

	// Named gRPC clients (grpc_clients.<name>.*) get their defaults per name in
	// RegisterGRPCClients, once the names are known from the config file and env.

	// Legacy single gRPC client (deprecated, see Scheme.GRPCClient)
	viper.SetDefault("grpc_client.enabled", false)
	viper.SetDefault("grpc_client.address", "localhost:9090")
	viper.SetDefault("grpc_client.timeout", "30s")
	viper.SetDefault("grpc_client.keep_alive.time", "10s")
	viper.SetDefault("grpc_client.keep_alive.timeout", "1s")
	viper.SetDefault("grpc_client.keep_alive.permit_without_stream", true)
	setTLSDefaults("grpc_client.tls", clientTLSDefaults)

	// HTTP module defaults
	viper.SetDefault("http.enabled", false)
	viper.SetDefault("http.host", "0.0.0.0")
	viper.SetDefault("http.port", 8080)
	viper.SetDefault("http.timeout", "30s")
	viper.SetDefault("http.swagger_spec", "./api/swagger.yaml")
	viper.SetDefault("http.mock_auth", false)
	viper.SetDefault("http.admin_emails", []string{})

	// Health port defaults (plaintext probes for Kubernetes; env HEALTH_ENABLED, HEALTH_PORT)
	viper.SetDefault("health.enabled", false)
	viper.SetDefault("health.host", "0.0.0.0")
	viper.SetDefault("health.port", 8081)
	viper.SetDefault("health.shutdown_delay", "0s")
	viper.SetDefault("health.readiness_exempt", []string{})

	// CORS defaults
	viper.SetDefault("http.cors.enabled", true)
	viper.SetDefault("http.cors.allowed_origins", []string{"*"})
	viper.SetDefault("http.cors.allowed_methods", []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"})
	viper.SetDefault("http.cors.allowed_headers", []string{"*"})
	viper.SetDefault("http.cors.max_age", 3600)

	// Rate limit defaults
	viper.SetDefault("http.rate_limit.enabled", false)
	viper.SetDefault("http.rate_limit.requests_per_sec", 100.0)
	viper.SetDefault("http.rate_limit.burst", 20)
	viper.SetDefault("http.rate_limit.idle_ttl", "5m")
	viper.SetDefault("http.rate_limit.trusted_proxies", []string{})
	viper.SetDefault("http.rate_limit.backend", "memory")          // memory | redis (redis requires redis.enabled)
	viper.SetDefault("http.rate_limit.fail_open", true)            // allow requests when the redis backend errors
	viper.SetDefault("http.rate_limit.client_ip_header", "")       // e.g. Ali-Cdn-Real-Ip; read only from trusted_proxies
	viper.SetDefault("http.rate_limit.trust_forwarded_for", false) // X-Forwarded-For is opt-in
	viper.SetDefault("http.rate_limit.redis.key_prefix", "rl:")
	viper.SetDefault("http.rate_limit.session.header", "") // e.g. X-Session-Id
	viper.SetDefault("http.rate_limit.session.cookie", "") // e.g. cc_sid
	// Per-route limits: registering a route's keys lets env vars such as
	// HTTP_RATE_LIMIT_ROUTES_GETUSERBYEMAIL_RATE bind (viper only binds env
	// for known keys). Rate 0 = the route uses the default limit.
	for _, route := range RateLimitRoutes() {
		SetRateLimitRouteDefaults(route, RateLimitRouteConfig{})
	}

	// Auth service defaults (for future use)
	viper.SetDefault("http.auth_service.address", "localhost:9091")
	viper.SetDefault("http.auth_service.timeout", "5s")

	// WebSocket module defaults
	viper.SetDefault("websocket.enabled", false)
	viper.SetDefault("websocket.host", "0.0.0.0")
	viper.SetDefault("websocket.port", 8082)
	viper.SetDefault("websocket.timeout", "30s")
	viper.SetDefault("websocket.read_buffer_size", 1024)
	viper.SetDefault("websocket.write_buffer_size", 1024)
	viper.SetDefault("websocket.max_message_size", 512000) // 500KB
	viper.SetDefault("websocket.ping_interval", "54s")
	viper.SetDefault("websocket.pong_wait", "60s")
	viper.SetDefault("websocket.write_wait", "10s")

	// WebSocket connection limits
	viper.SetDefault("websocket.limits.max_connections", 0)          // 0 = unlimited
	viper.SetDefault("websocket.limits.max_connections_per_room", 0) // 0 = unlimited

	// Redis module defaults (plaintext localhost for local dev)
	viper.SetDefault("redis.enabled", false)
	viper.SetDefault("redis.address", "localhost:6379")
	viper.SetDefault("redis.username", "")
	viper.SetDefault("redis.password", "")
	viper.SetDefault("redis.db", 0)
	viper.SetDefault("redis.pool_size", 0) // 0 = go-redis default (10 per CPU)
	viper.SetDefault("redis.min_idle_conns", 0)
	viper.SetDefault("redis.dial_timeout", "5s")
	viper.SetDefault("redis.read_timeout", "3s")
	viper.SetDefault("redis.write_timeout", "3s")
	viper.SetDefault("redis.tls.enabled", false)
	viper.SetDefault("redis.tls.ca_file", "")
	viper.SetDefault("redis.tls.server_name", "")
	viper.SetDefault("redis.require_on_start", true) // false: start even if Redis is down (reconnects lazily)

	// NATS JetStream module defaults
	viper.SetDefault("nats.enabled", false)
	viper.SetDefault("nats.url", "nats://localhost:4222")
	viper.SetDefault("nats.name", "microservice-template")
	// Auth keys need defaults too: AutomaticEnv only resolves keys viper already
	// knows, so without them NATS_USER/NATS_PASSWORD/... never reach the config.
	viper.SetDefault("nats.user", "")
	viper.SetDefault("nats.password", "")
	viper.SetDefault("nats.token", "")
	viper.SetDefault("nats.creds_file", "")
	viper.SetDefault("nats.tls.ca_file", "")   // empty = system CA pool
	viper.SetDefault("nats.tls.cert_file", "") // client cert for mTLS (with key_file)
	viper.SetDefault("nats.tls.key_file", "")
	viper.SetDefault("nats.connect_timeout", "5s")
	viper.SetDefault("nats.reconnect_wait", "2s")
	viper.SetDefault("nats.max_reconnects", -1) // reconnect forever
	viper.SetDefault("nats.publish_timeout", "5s")
	viper.SetDefault("nats.publish_retries", 3)
	viper.SetDefault("nats.publish_retry_wait", "200ms")
	viper.SetDefault("nats.nak_delay", "5s")
}

// RateLimitRoutes names the routes (swagger operationIds) whose
// http.rate_limit.routes.<name>.* keys are registered as defaults, so their
// limits can be set from env vars alone. Add your API's operationIds here.
func RateLimitRoutes() []string {
	return []string{"getUserByEmail"}
}

// SetRateLimitRouteDefaults registers the http.rate_limit.routes.<name>.*
// defaults for one route. Viper lowercases keys, so the env var for route
// "createSignup" is HTTP_RATE_LIMIT_ROUTES_CREATESIGNUP_RATE.
func SetRateLimitRouteDefaults(name string, route RateLimitRouteConfig) {
	prefix := "http.rate_limit.routes." + strings.ToLower(name) + "."
	viper.SetDefault(prefix+"match", route.Match)
	viper.SetDefault(prefix+"period", route.Period)
	viper.SetDefault(prefix+"rate", route.Rate)
	viper.SetDefault(prefix+"burst", route.Burst)
}
