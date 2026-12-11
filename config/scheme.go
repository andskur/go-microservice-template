// Package config defines application configuration defaults and schema.
package config

// TLSConfig holds TLS / mTLS settings shared by servers and clients.
// Certificates and the CA bundle are reloaded from disk when they change.
type TLSConfig struct {
	CertFile       string `mapstructure:"cert_file"`       // PEM certificate chain (e.g. /etc/tls/tls.crt)
	KeyFile        string `mapstructure:"key_file"`        // PEM private key (e.g. /etc/tls/tls.key)
	CAFile         string `mapstructure:"ca_file"`         // PEM CA bundle to verify the peer (e.g. /etc/tls/ca.crt)
	ServerName     string `mapstructure:"server_name"`     // Client only: expected server name (default: host of address)
	ReloadInterval string `mapstructure:"reload_interval"` // Max interval between file checks (e.g. "30s"; "0s" = every handshake)
	Enabled        bool   `mapstructure:"enabled"`         // Enable TLS (plaintext when false)
	// RequireClientCert (server only) requires and verifies client certificates against CAFile (mTLS).
	RequireClientCert bool `mapstructure:"require_client_cert"`
}

// GRPCConfig holds gRPC server settings.
type GRPCConfig struct {
	TLS              *TLSConfig `mapstructure:"tls"` // TLS / mTLS settings
	Host             string     `mapstructure:"host"`
	Timeout          string     `mapstructure:"timeout"`
	MaxSendMsgSize   int        `mapstructure:"max_send_msg_size"`
	MaxRecvMsgSize   int        `mapstructure:"max_recv_msg_size"`
	Port             int        `mapstructure:"port"`
	NumStreamWorkers uint32     `mapstructure:"num_stream_workers"`
	Enabled          bool       `mapstructure:"enabled"`
}

// GRPCClientConfig holds the settings of one gRPC client (one outgoing
// connection to a peer service). Named clients live under
// `grpc_clients.<name>.*`; the deprecated single client under `grpc_client.*`.
type GRPCClientConfig struct {
	KeepAlive *KeepAliveConfig `mapstructure:"keep_alive"` // Keep-alive settings
	TLS       *TLSConfig       `mapstructure:"tls"`        // TLS / mTLS settings (grpc_clients.<name>.tls.*)
	Address   string           `mapstructure:"address"`    // Peer service address (e.g., "waitlist:9090")
	Timeout   string           `mapstructure:"timeout"`    // Default per-call timeout (e.g., "30s")
	// Enabled switches the client on. A named client is enabled by default once
	// it is declared; the legacy `grpc_client` is disabled by default.
	Enabled bool `mapstructure:"enabled"`
}

// KeepAliveConfig holds gRPC keep-alive settings.
type KeepAliveConfig struct {
	Time                string `mapstructure:"time"`                  // Send pings interval (e.g., "10s")
	Timeout             string `mapstructure:"timeout"`               // Ping ack timeout (e.g., "1s")
	PermitWithoutStream bool   `mapstructure:"permit_without_stream"` // Send pings even without active streams
}

// HealthConfig holds settings for the plaintext health port: a small HTTP
// server for Kubernetes liveness (/health) and readiness (/ready) probes,
// separate from the main HTTP module. It carries no API traffic and must not
// be exposed by the Kubernetes Service.
type HealthConfig struct {
	Host string `mapstructure:"host"` // Bind address (e.g., "0.0.0.0" so the kubelet can reach the pod IP)
	// ShutdownDelay is how long /ready reports 503 before the other modules
	// stop on shutdown (e.g., "5s"), so the pod leaves the Service endpoints
	// before its transports close. "0s" = no wait.
	ShutdownDelay string `mapstructure:"shutdown_delay"`
	// ReadinessExempt lists module names (e.g., ["redis"]) whose failing
	// HealthCheck is reported in the /ready body but does not fail /ready.
	// Env: HEALTH_READINESS_EXEMPT=redis,nats.
	ReadinessExempt []string `mapstructure:"readiness_exempt"`
	Port            int      `mapstructure:"port"`    // Listen port (e.g., 8081)
	Enabled         bool     `mapstructure:"enabled"` // Enable the health port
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
	IdleTTL string `mapstructure:"idle_ttl"` // Evict per-client limiters idle this long (e.g., "5m")
	// TrustedProxies lists proxy IPs/CIDRs (e.g. the load balancer subnet) whose
	// X-Forwarded-For header is honored. Empty = always key on the TCP peer.
	TrustedProxies []string `mapstructure:"trusted_proxies"`
	// RequestsPerSec is the sustained request rate per client IP (e.g., 100.0).
	RequestsPerSec float64 `mapstructure:"requests_per_sec"`
	Burst          int     `mapstructure:"burst"`   // Burst size (e.g., 20)
	Enabled        bool    `mapstructure:"enabled"` // Enable rate limiting middleware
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
	Port            int             `mapstructure:"port"`              // Server port (e.g., 8082)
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

	// GRPCClients holds the named gRPC clients (`grpc_clients.<name>.*`, env
	// `GRPC_CLIENTS_<NAME>_ADDRESS`). Empty by default: no client is dialed.
	// Use EnabledGRPCClients to read it together with the legacy GRPCClient.
	GRPCClients map[string]*GRPCClientConfig `mapstructure:"grpc_clients"`

	// GRPCClient is the single client of earlier template versions (`grpc_client.*`).
	//
	// Deprecated: use GRPCClients. When enabled it is registered as the named
	// client LegacyGRPCClientName, unless grpc_clients already declares that name.
	GRPCClient *GRPCClientConfig `mapstructure:"grpc_client"`

	// HTTP configuration for HTTP module (optional; nil if disabled).
	HTTP *HTTPConfig `mapstructure:"http"`

	// Health configuration for the plaintext health port (optional; nil if disabled).
	Health *HealthConfig `mapstructure:"health"`

	// WebSocket configuration for WebSocket module (optional; nil if disabled).
	WebSocket *WebSocketConfig `mapstructure:"websocket"`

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
