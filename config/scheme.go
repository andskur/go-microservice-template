// Package config defines application configuration defaults and schema.
package config

// GRPCConfig holds gRPC server settings.
type GRPCConfig struct {
	Host             string `mapstructure:"host"`
	Timeout          string `mapstructure:"timeout"`
	MaxSendMsgSize   int    `mapstructure:"max_send_msg_size"`
	MaxRecvMsgSize   int    `mapstructure:"max_recv_msg_size"`
	Port             int    `mapstructure:"port"`
	NumStreamWorkers uint32 `mapstructure:"num_stream_workers"`
	Enabled          bool   `mapstructure:"enabled"`
}

// GRPCClientConfig holds gRPC client settings for connecting to external services.
type GRPCClientConfig struct {
	KeepAlive *KeepAliveConfig `mapstructure:"keep_alive"` // Keep-alive settings
	Address   string           `mapstructure:"address"`    // External service address (e.g., "user-service:9090")
	Timeout   string           `mapstructure:"timeout"`    // Request timeout (e.g., "30s")
	Enabled   bool             `mapstructure:"enabled"`    // Enable gRPC client module
}

// KeepAliveConfig holds gRPC keep-alive settings.
type KeepAliveConfig struct {
	Time                string `mapstructure:"time"`                  // Send pings interval (e.g., "10s")
	Timeout             string `mapstructure:"timeout"`               // Ping ack timeout (e.g., "1s")
	PermitWithoutStream bool   `mapstructure:"permit_without_stream"` // Send pings even without active streams
}

// HTTPConfig holds HTTP server settings.
type HTTPConfig struct {
	// Pointers first to reduce padding.
	CORS        *CORSConfig        `mapstructure:"cors"`         // CORS settings
	RateLimit   *RateLimitConfig   `mapstructure:"rate_limit"`   // Rate limiting
	AuthService *AuthServiceConfig `mapstructure:"auth_service"` // External auth service (JWT validation)

	Host        string   `mapstructure:"host"`         // Server host (e.g., "0.0.0.0" or "localhost")
	Timeout     string   `mapstructure:"timeout"`      // Request timeout (e.g., "30s")
	SwaggerSpec string   `mapstructure:"swagger_spec"` // Path to swagger.yaml
	AdminEmails []string `mapstructure:"admin_emails"` // Admin user emails for role checking
	Port        int      `mapstructure:"port"`         // Server port (e.g., 8080)

	Enabled  bool `mapstructure:"enabled"`   // Enable HTTP module
	MockAuth bool `mapstructure:"mock_auth"` // Enable mock auth for testing (bypasses the auth service)
}

// CORSConfig holds CORS settings.
type CORSConfig struct {
	AllowedOrigins []string `mapstructure:"allowed_origins"` // ["*"] or ["https://myapp.com"]
	AllowedMethods []string `mapstructure:"allowed_methods"` // ["GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"]
	AllowedHeaders []string `mapstructure:"allowed_headers"` // ["*"] or specific headers
	MaxAge         int      `mapstructure:"max_age"`         // Preflight cache duration in seconds
	Enabled        bool     `mapstructure:"enabled"`         // Enable CORS middleware
}

// RateLimitConfig holds rate limiting settings.
type RateLimitConfig struct {
	// Routes sets per-route limits, keyed by a route name. A route matches by
	// its Match ("METHOD /swagger/path/{template}") or, without Match, by the
	// swagger operationId equal to the name (case-insensitive). Unlisted
	// routes share the default limit (RequestsPerSec/Burst).
	Routes  map[string]*RateLimitRouteConfig `mapstructure:"routes"`
	Redis   *RateLimitRedisConfig            `mapstructure:"redis"`   // Redis backend settings
	Session *RateLimitSessionConfig          `mapstructure:"session"` // Optional per-session key

	IdleTTL string `mapstructure:"idle_ttl"` // Evict per-client limiters idle this long (e.g., "5m"); memory backend only
	// Backend stores the limits: "memory" (per replica, default) or "redis"
	// (shared across replicas; requires redis.enabled=true).
	Backend string `mapstructure:"backend"`
	// ClientIPHeader holds the client IP set by a trusted proxy (e.g.
	// "Ali-Cdn-Real-Ip"; default empty = off); read only when the TCP peer is
	// in TrustedProxies. Set it only when that proxy overwrites the header.
	ClientIPHeader string `mapstructure:"client_ip_header"`
	// TrustedProxies lists the IPs/CIDRs of direct peers (e.g. the ingress)
	// whose ClientIPHeader is honored. Empty = always key on the TCP peer.
	TrustedProxies []string `mapstructure:"trusted_proxies"`
	// RequestsPerSec is the default sustained request rate per key (e.g., 100.0).
	RequestsPerSec float64 `mapstructure:"requests_per_sec"`
	Burst          int     `mapstructure:"burst"`   // Default burst size (e.g., 20)
	Enabled        bool    `mapstructure:"enabled"` // Enable rate limiting middleware
	// FailOpen allows requests when the backend (Redis) fails; false rejects them with 503.
	FailOpen bool `mapstructure:"fail_open"`
	// TrustForwardedFor (opt-in) also reads X-Forwarded-For from trusted peers
	// (right-most hop that is not a trusted proxy) when ClientIPHeader is absent.
	TrustForwardedFor bool `mapstructure:"trust_forwarded_for"`
}

// RateLimitRouteConfig is the limit of one route: Rate requests per Period,
// with up to Burst at once.
type RateLimitRouteConfig struct {
	Match  string `mapstructure:"match"`  // "POST /signups"; empty = the route name is the operationId
	Period string `mapstructure:"period"` // e.g. "1s", "1m"; empty = 1s
	Rate   int    `mapstructure:"rate"`   // Requests per period; 0 = route not configured (default limit)
	Burst  int    `mapstructure:"burst"`  // Max requests at once; 0 = Rate
}

// RateLimitRedisConfig holds settings of the Redis rate limit backend.
type RateLimitRedisConfig struct {
	KeyPrefix string `mapstructure:"key_prefix"` // Prefix of every limiter key (default "rl:")
}

// RateLimitSessionConfig names where an optional session id is read from.
// When a request carries one, it is limited per session in addition to per
// client IP; a missing or spoofed id never removes the IP limit.
type RateLimitSessionConfig struct {
	Header string `mapstructure:"header"` // e.g. "X-Session-Id"; empty = not used
	Cookie string `mapstructure:"cookie"` // e.g. "cc_sid"; empty = not used (header wins when both are present)
}

// AuthServiceConfig holds settings for the external auth (JWT validation) service.
type AuthServiceConfig struct {
	Address string `mapstructure:"address"` // gRPC address (e.g., "localhost:9091")
	Timeout string `mapstructure:"timeout"` // Request timeout (e.g., "5s")
}

// WebSocketConfig holds WebSocket server settings.
type WebSocketConfig struct {
	Limits          *WSLimitsConfig `mapstructure:"limits"`            // Connection limits
	Host            string          `mapstructure:"host"`              // Server host (e.g., "0.0.0.0")
	Timeout         string          `mapstructure:"timeout"`           // Connection timeout (e.g., "30s")
	PingInterval    string          `mapstructure:"ping_interval"`     // Ping keepalive interval (e.g., "54s")
	PongWait        string          `mapstructure:"pong_wait"`         // Pong response timeout (e.g., "60s")
	WriteWait       string          `mapstructure:"write_wait"`        // Write deadline (e.g., "10s")
	MaxMessageSize  int64           `mapstructure:"max_message_size"`  // Max message size in bytes
	Port            int             `mapstructure:"port"`              // Server port (e.g., 8081)
	ReadBufferSize  int             `mapstructure:"read_buffer_size"`  // Read buffer size in bytes
	WriteBufferSize int             `mapstructure:"write_buffer_size"` // Write buffer size in bytes
	Enabled         bool            `mapstructure:"enabled"`           // Enable WebSocket module
}

// WSLimitsConfig holds WebSocket connection limit settings.
type WSLimitsConfig struct {
	MaxConnections        int `mapstructure:"max_connections"`          // Global max connections (0 = unlimited)
	MaxConnectionsPerRoom int `mapstructure:"max_connections_per_room"` // Per-room max connections (0 = unlimited)
}

// Scheme represents the application configuration scheme.
type Scheme struct {
	// Database configuration for repository module (optional; nil if disabled).
	Database *DatabaseConfig `mapstructure:"database"`

	// GRPC configuration for gRPC module (optional; nil if disabled).
	GRPC *GRPCConfig `mapstructure:"grpc"`

	// GRPCClient configuration for gRPC client module (optional; nil if disabled).
	GRPCClient *GRPCClientConfig `mapstructure:"grpc_client"`

	// HTTP configuration for HTTP module (optional; nil if disabled).
	HTTP *HTTPConfig `mapstructure:"http"`

	// WebSocket configuration for WebSocket module (optional; nil if disabled).
	WebSocket *WebSocketConfig `mapstructure:"websocket"`

	// Redis configuration for the Redis module (optional; nil if disabled).
	Redis *RedisConfig `mapstructure:"redis"`

	// Env is the application environment (e.g. prod, dev, local).
	Env string `mapstructure:"env"`
}

// DatabaseConfig holds database connection settings.
type DatabaseConfig struct {
	Driver          string `mapstructure:"driver"` // postgres, mysql, sqlite
	Host            string `mapstructure:"host"`
	Name            string `mapstructure:"name"` // database name
	User            string `mapstructure:"user"`
	Password        string `mapstructure:"password"`
	SSLMode         string `mapstructure:"ssl_mode"` // disable, require, verify-full
	Port            int    `mapstructure:"port"`
	MaxOpenConns    int    `mapstructure:"max_open_conns"`
	MaxIdleConns    int    `mapstructure:"max_idle_conns"`
	ConnMaxLifetime int    `mapstructure:"conn_max_lifetime"` // seconds
	Enabled         bool   `mapstructure:"enabled"`
}

// RedisConfig holds Redis client settings.
type RedisConfig struct {
	TLS          *RedisTLSConfig `mapstructure:"tls"`            // TLS settings
	Address      string          `mapstructure:"address"`        // host:port (e.g., "localhost:6379")
	Username     string          `mapstructure:"username"`       // ACL username (Redis 6+); empty = default user
	Password     string          `mapstructure:"password"`       // Password; empty = no AUTH
	DialTimeout  string          `mapstructure:"dial_timeout"`   // Connect timeout (e.g., "5s")
	ReadTimeout  string          `mapstructure:"read_timeout"`   // Socket read timeout (e.g., "3s")
	WriteTimeout string          `mapstructure:"write_timeout"`  // Socket write timeout (e.g., "3s")
	DB           int             `mapstructure:"db"`             // Logical database number
	PoolSize     int             `mapstructure:"pool_size"`      // Max connections; 0 = go-redis default (10 per CPU)
	MinIdleConns int             `mapstructure:"min_idle_conns"` // Idle connections kept open
	Enabled      bool            `mapstructure:"enabled"`        // Enable Redis module
	// RequireOnStart fails startup when Redis is unreachable at Init (default true).
	RequireOnStart bool `mapstructure:"require_on_start"`
}

// RedisTLSConfig holds TLS settings for the Redis connection.
type RedisTLSConfig struct {
	CAFile     string `mapstructure:"ca_file"`     // PEM CA bundle to verify the server; empty = system roots
	ServerName string `mapstructure:"server_name"` // Name to verify; empty = host part of address
	Enabled    bool   `mapstructure:"enabled"`     // Connect over TLS
}
