package config

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// loadRateLimit mirrors cmd/root initializeConfig: defaults, a YAML file,
// then env vars (HTTP_RATE_LIMIT_...) on top.
func loadRateLimit(t *testing.T, yaml string, extraRoutes ...string) *RateLimitConfig {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)

	setDefaults()
	for _, r := range extraRoutes {
		SetRateLimitRouteDefaults(r, RateLimitRouteConfig{})
	}
	viper.SetConfigType("yaml")
	if err := viper.ReadConfig(strings.NewReader(yaml)); err != nil {
		t.Fatalf("read config: %v", err)
	}
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()
	viper.AllowEmptyEnv(true)

	var cfg Scheme
	if err := viper.Unmarshal(&cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if cfg.HTTP == nil || cfg.HTTP.RateLimit == nil {
		t.Fatal("http.rate_limit missing")
	}
	return cfg.HTTP.RateLimit
}

const rateLimitYAML = `
http:
  rate_limit:
    enabled: true
    backend: redis
    trusted_proxies: ["10.0.0.0/8"]
    routes:
      createSignup:
        match: "POST /signups"
        rate: 5
        period: 1m
        burst: 2
`

func TestRateLimitDefaults(t *testing.T) {
	rl := loadRateLimit(t, "")
	if rl.ClientIPHeader != "" {
		t.Errorf("client_ip_header = %q, want empty (off) by default", rl.ClientIPHeader)
	}
	if rl.TrustForwardedFor {
		t.Error("trust_forwarded_for must default to false")
	}
	if rl.Redis == nil || rl.Redis.KeyPrefix != "rl:" {
		t.Errorf("redis.key_prefix = %+v", rl.Redis)
	}
	if rl.Session == nil || rl.Session.Header != "" || rl.Session.Cookie != "" {
		t.Errorf("session = %+v, want empty", rl.Session)
	}
	// Registered routes exist as placeholders (rate 0 = default limit).
	if r := rl.Routes["getuserbyemail"]; r == nil || r.Rate != 0 {
		t.Errorf("routes.getuserbyemail = %+v, want placeholder", r)
	}
}

func TestRateLimitRoutesFromFile(t *testing.T) {
	rl := loadRateLimit(t, rateLimitYAML)
	got := rl.Routes["createsignup"] // viper lowercases keys
	want := RateLimitRouteConfig{Match: "POST /signups", Rate: 5, Period: "1m", Burst: 2}
	if got == nil || *got != want {
		t.Fatalf("routes.createsignup = %+v, want %+v", got, want)
	}
	if len(rl.TrustedProxies) != 1 || rl.TrustedProxies[0] != "10.0.0.0/8" {
		t.Fatalf("trusted_proxies = %v", rl.TrustedProxies)
	}
}

func TestRateLimitRoutesFromEnv(t *testing.T) {
	// Registered route (config.RateLimitRoutes): env alone is enough.
	t.Setenv("HTTP_RATE_LIMIT_ROUTES_GETUSERBYEMAIL_RATE", "3")
	t.Setenv("HTTP_RATE_LIMIT_ROUTES_GETUSERBYEMAIL_PERIOD", "10s")
	// Route from the file: env overrides the file.
	t.Setenv("HTTP_RATE_LIMIT_ROUTES_CREATESIGNUP_RATE", "7")
	// Route registered by the service (e.g. the gateway's setDefaults).
	t.Setenv("HTTP_RATE_LIMIT_ROUTES_CREATEORACLE_RATE", "2")
	t.Setenv("HTTP_RATE_LIMIT_ROUTES_CREATEORACLE_MATCH", "POST /oracle")
	// Not registered anywhere: viper cannot see it (documented caveat).
	t.Setenv("HTTP_RATE_LIMIT_ROUTES_UNKNOWNROUTE_RATE", "9")
	// Other new keys.
	t.Setenv("HTTP_RATE_LIMIT_SESSION_HEADER", "X-Session-Id")
	t.Setenv("HTTP_RATE_LIMIT_REDIS_KEY_PREFIX", "staging:rl:")
	t.Setenv("HTTP_RATE_LIMIT_CLIENT_IP_HEADER", "X-Real-Ip")

	rl := loadRateLimit(t, rateLimitYAML, "createOracle")

	tests := map[string]RateLimitRouteConfig{
		"getuserbyemail": {Rate: 3, Period: "10s"},
		"createsignup":   {Match: "POST /signups", Rate: 7, Period: "1m", Burst: 2},
		"createoracle":   {Match: "POST /oracle", Rate: 2},
	}
	for name, want := range tests {
		if got := rl.Routes[name]; got == nil || *got != want {
			t.Errorf("routes.%s = %+v, want %+v", name, got, want)
		}
	}
	if _, ok := rl.Routes["unknownroute"]; ok {
		t.Error("unregistered route must not appear from env alone")
	}
	if rl.Session.Header != "X-Session-Id" || rl.Redis.KeyPrefix != "staging:rl:" || rl.ClientIPHeader != "X-Real-Ip" {
		t.Errorf("env overrides not applied: session=%+v redis=%+v header=%q", rl.Session, rl.Redis, rl.ClientIPHeader)
	}
}
