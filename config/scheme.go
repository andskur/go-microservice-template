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

	// NATS configuration for the NATS JetStream module (optional; nil if disabled).
	NATS *NATSConfig `mapstructure:"nats"`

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

// NATSConfig holds NATS connection and JetStream settings.
type NATSConfig struct {
	URL              string               `mapstructure:"url"`                // Server URL(s), comma-separated
	Name             string               `mapstructure:"name"`               // Client connection name
	User             string               `mapstructure:"user"`               // Username (with password)
	Password         string               `mapstructure:"password"`           // Password (with user)
	Token            string               `mapstructure:"token"`              // Auth token
	CredsFile        string               `mapstructure:"creds_file"`         // Path to a .creds file (JWT + NKey)
	ConnectTimeout   string               `mapstructure:"connect_timeout"`    // Dial timeout (e.g., "5s")
	ReconnectWait    string               `mapstructure:"reconnect_wait"`     // Wait between reconnect attempts
	PublishTimeout   string               `mapstructure:"publish_timeout"`    // Per-attempt publish ack timeout
	PublishRetryWait string               `mapstructure:"publish_retry_wait"` // Initial publish retry backoff (doubles)
	NakDelay         string               `mapstructure:"nak_delay"`          // Redelivery delay after handler error
	TLS              NATSTLSConfig        `mapstructure:"tls"`                // Custom CA and client certificate (mTLS)
	Streams          []NATSStreamConfig   `mapstructure:"streams"`            // Streams created/updated on Init
	Consumers        []NATSConsumerConfig `mapstructure:"consumers"`          // Durable pull consumers created/updated on Init
	MaxReconnects    int                  `mapstructure:"max_reconnects"`     // -1 = reconnect forever
	PublishRetries   int                  `mapstructure:"publish_retries"`    // Extra publish attempts after the first
	Enabled          bool                 `mapstructure:"enabled"`            // Enable NATS module
}

// NATSTLSConfig holds optional TLS files for the NATS connection. Empty
// fields keep the default (system CA pool, no client certificate).
type NATSTLSConfig struct {
	CAFile   string `mapstructure:"ca_file"`   // PEM CA bundle used to verify the server
	CertFile string `mapstructure:"cert_file"` // PEM client certificate (mTLS); requires key_file
	KeyFile  string `mapstructure:"key_file"`  // PEM client private key (mTLS); requires cert_file
}

// NATSStreamConfig describes a JetStream stream.
type NATSStreamConfig struct {
	Name       string   `mapstructure:"name"`       // Stream name (e.g., "JOBS")
	Retention  string   `mapstructure:"retention"`  // limits, interest or workqueue
	MaxAge     string   `mapstructure:"max_age"`    // Max message age (e.g., "24h"); empty = unlimited
	Storage    string   `mapstructure:"storage"`    // file or memory
	Duplicates string   `mapstructure:"duplicates"` // Msg-ID dedup window (e.g., "2m"); empty = server default
	Subjects   []string `mapstructure:"subjects"`   // Subjects bound to the stream (e.g., ["jobs.>"])
	Replicas   int      `mapstructure:"replicas"`   // Replica count (1 for a single server)
}

// NATSConsumerConfig describes a durable pull consumer.
type NATSConsumerConfig struct {
	Stream        string   `mapstructure:"stream"`          // Stream name
	Durable       string   `mapstructure:"durable"`         // Durable consumer name
	FilterSubject string   `mapstructure:"filter_subject"`  // Optional subject filter
	AckWait       string   `mapstructure:"ack_wait"`        // Redelivery timeout for unacked messages (e.g., "30s")
	Backoff       []string `mapstructure:"backoff"`         // Redelivery delays (e.g., ["1s", "5s", "30s"])
	MaxDeliver    int      `mapstructure:"max_deliver"`     // Max delivery attempts (-1/0 = unlimited)
	MaxAckPending int      `mapstructure:"max_ack_pending"` // Max unacked messages in flight (0 = server default)
	Workers       int      `mapstructure:"workers"`         // Concurrent handler goroutines (default 1)
}
