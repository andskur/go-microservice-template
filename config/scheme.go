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

	// Redis configuration for the Redis module (optional; nil if disabled).
	Redis *RedisConfig `mapstructure:"redis"`

	// NATS configuration for the NATS JetStream module (optional; nil if disabled).
	NATS *NATSConfig `mapstructure:"nats"`

	// Log configures the shared logger (format and level).
	Log *LogConfig `mapstructure:"log"`

	// Tracing configures OpenTelemetry tracing (optional; off by default).
	Tracing *TracingConfig `mapstructure:"tracing"`

	// Env is the application environment (e.g. prod, dev, local).
	Env string `mapstructure:"env"`
}

// LogConfig holds logger settings.
type LogConfig struct {
	Format string `mapstructure:"format"` // text (default, stderr) or json (stdout, for Loki etc.)
	Level  string `mapstructure:"level"`  // trace, debug, info (default), warn, error; fatal/panic rejected
}

// TracingConfig holds OpenTelemetry tracing settings.
type TracingConfig struct {
	Endpoint    string  `mapstructure:"endpoint"`     // OTLP collector host:port (e.g. "localhost:4317")
	Protocol    string  `mapstructure:"protocol"`     // OTLP transport: grpc (default) or http
	SampleRatio float64 `mapstructure:"sample_ratio"` // 0..1, ParentBased(TraceIDRatioBased)
	Insecure    bool    `mapstructure:"insecure"`     // plaintext connection to the collector
	// PublicEndpoint: HTTP server ignores incoming trace context/baggage (new root span, remote parent as link).
	PublicEndpoint bool `mapstructure:"public_endpoint"`
	Enabled        bool `mapstructure:"enabled"` // Enable tracing module
}

// DatabaseConfig holds database connection settings.
type DatabaseConfig struct {
	Driver          string `mapstructure:"driver"` // postgres, mysql, sqlite
	Host            string `mapstructure:"host"`
	Name            string `mapstructure:"name"` // database name
	User            string `mapstructure:"user"`
	Password        string `mapstructure:"password"`
	SSLMode         string `mapstructure:"ssl_mode"`        // disable, require, verify-ca, verify-full
	SSLRootCert     string `mapstructure:"ssl_root_cert"`   // PEM CA bundle for verify-ca/verify-full; empty = system roots
	DialTimeout     string `mapstructure:"dial_timeout"`    // TCP connect timeout (e.g. "5s")
	ReadTimeout     string `mapstructure:"read_timeout"`    // socket read timeout per call (e.g. "10s")
	WriteTimeout    string `mapstructure:"write_timeout"`   // socket write timeout per call (e.g. "5s")
	MigrateTimeout  string `mapstructure:"migrate_timeout"` // socket read/write timeout for the migrate command (e.g. "15m")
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
