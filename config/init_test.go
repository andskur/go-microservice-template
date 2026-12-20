package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestDefaultsSetEnvProd(t *testing.T) {
	t.Cleanup(func() { viper.Reset() })
	viper.Reset()

	setDefaults()

	if got := viper.GetString("env"); got != "prod" {
		t.Fatalf("expected env default prod, got %q", got)
	}
}

// loadFromEnv mirrors initializeConfig in cmd/root: defaults, the "." -> "_"
// env key replacer, AutomaticEnv and AllowEmptyEnv, then Unmarshal.
func loadFromEnv(t *testing.T) *Scheme {
	t.Helper()
	t.Cleanup(func() { viper.Reset() })
	viper.Reset()
	setDefaults()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()
	viper.AllowEmptyEnv(true)

	cfg := &Scheme{}
	if err := viper.Unmarshal(cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return cfg
}

func TestHealthDefaults(t *testing.T) {
	t.Cleanup(func() { viper.Reset() })

	cfg := loadFromEnv(t)
	if cfg.Health == nil {
		t.Fatal("expected health config from defaults")
	}
	if cfg.Health.Enabled {
		t.Error("health port must be off by default")
	}
	if cfg.Health.Port != 8081 {
		t.Errorf("health port default: got %d, want 8081", cfg.Health.Port)
	}
	if cfg.Health.Host != "0.0.0.0" {
		t.Errorf("health host default: got %q, want 0.0.0.0", cfg.Health.Host)
	}
	if cfg.Health.ShutdownDelay != "0s" {
		t.Errorf("health shutdown_delay default: got %q, want 0s", cfg.Health.ShutdownDelay)
	}
	if len(cfg.Health.ReadinessExempt) != 0 {
		t.Errorf("health readiness_exempt default: got %v, want empty", cfg.Health.ReadinessExempt)
	}
}

func TestHealthFromEnv(t *testing.T) {
	t.Cleanup(func() { viper.Reset() })
	// The deploy charts set these names.
	t.Setenv("HEALTH_ENABLED", "true")
	t.Setenv("HEALTH_PORT", "9091")
	t.Setenv("HEALTH_HOST", "10.0.0.1")
	t.Setenv("HEALTH_SHUTDOWN_DELAY", "5s")
	t.Setenv("HEALTH_READINESS_EXEMPT", "redis,nats")

	cfg := loadFromEnv(t)
	if !cfg.Health.Enabled {
		t.Error("HEALTH_ENABLED=true not applied")
	}
	if cfg.Health.Port != 9091 {
		t.Errorf("HEALTH_PORT: got %d, want 9091", cfg.Health.Port)
	}
	if cfg.Health.Host != "10.0.0.1" {
		t.Errorf("HEALTH_HOST: got %q", cfg.Health.Host)
	}
	if cfg.Health.ShutdownDelay != "5s" {
		t.Errorf("HEALTH_SHUTDOWN_DELAY: got %q", cfg.Health.ShutdownDelay)
	}
	if got := cfg.Health.ReadinessExempt; len(got) != 2 || got[0] != "redis" || got[1] != "nats" {
		t.Errorf("HEALTH_READINESS_EXEMPT: got %v, want [redis nats]", got)
	}
}

// The deploy charts probe the health port on 8081, so no other module may
// default to it.
func TestWebSocketDefaultPortDoesNotClashWithHealth(t *testing.T) {
	t.Cleanup(func() { viper.Reset() })

	cfg := loadFromEnv(t)
	if cfg.WebSocket.Port != 8082 {
		t.Errorf("websocket port default: got %d, want 8082", cfg.WebSocket.Port)
	}
	for name, port := range map[string]int{"http": cfg.HTTP.Port, "grpc": cfg.GRPC.Port, "websocket": cfg.WebSocket.Port} {
		if port == cfg.Health.Port {
			t.Errorf("%s default port %d clashes with the health port", name, port)
		}
	}
}

func TestNATSAuthFromEnv(t *testing.T) {
	t.Setenv("NATS_ENABLED", "true")
	t.Setenv("NATS_URL", "nats://nats.example:4222")
	t.Setenv("NATS_USER", "staging-oracle")
	t.Setenv("NATS_PASSWORD", "secret-from-env")
	t.Setenv("NATS_TOKEN", "token-from-env")
	t.Setenv("NATS_CREDS_FILE", "/etc/nats/app.creds")
	t.Setenv("NATS_TLS_CA_FILE", "/etc/nats/ca.pem")
	t.Setenv("NATS_TLS_CERT_FILE", "/etc/nats/tls.crt")
	t.Setenv("NATS_TLS_KEY_FILE", "/etc/nats/tls.key")

	cfg := loadFromEnv(t)
	if cfg.NATS == nil {
		t.Fatal("nats config is nil")
	}
	n := cfg.NATS
	if !n.Enabled || n.URL != "nats://nats.example:4222" {
		t.Errorf("enabled=%v url=%q", n.Enabled, n.URL)
	}
	if n.User != "staging-oracle" {
		t.Errorf("user = %q, want staging-oracle", n.User)
	}
	if n.Password != "secret-from-env" {
		t.Error("password not read from NATS_PASSWORD")
	}
	if n.Token != "token-from-env" {
		t.Error("token not read from NATS_TOKEN")
	}
	if n.CredsFile != "/etc/nats/app.creds" {
		t.Errorf("creds_file = %q, want /etc/nats/app.creds", n.CredsFile)
	}
	want := NATSTLSConfig{CAFile: "/etc/nats/ca.pem", CertFile: "/etc/nats/tls.crt", KeyFile: "/etc/nats/tls.key"}
	if n.TLS != want {
		t.Errorf("tls = %+v, want %+v", n.TLS, want)
	}
}

// TestNATSScalarKeysHaveDefaults guards the env mapping: every scalar
// nats.* key needs a viper default, or its env var is silently ignored.
func TestNATSScalarKeysHaveDefaults(t *testing.T) {
	t.Cleanup(func() { viper.Reset() })
	viper.Reset()
	setDefaults()

	checkScalarDefaults(t, "nats", reflect.TypeFor[NATSConfig]())
}

// checkScalarDefaults reports every scalar field of typ (recursing into
// nested structs) whose viper key has no default.
func checkScalarDefaults(t *testing.T, prefix string, typ reflect.Type) {
	t.Helper()
	for i := range typ.NumField() {
		f := typ.Field(i)
		key := prefix + "." + f.Tag.Get("mapstructure")
		if k := f.Type.Kind(); k == reflect.Struct {
			checkScalarDefaults(t, key, f.Type)
			continue
		} else if k == reflect.Slice || k == reflect.Map || k == reflect.Pointer {
			continue // lists come from a config file
		}
		if !viper.IsSet(key) {
			t.Errorf("%s (%s) has no default, so %s is ignored", key, f.Name,
				strings.ToUpper(strings.ReplaceAll(key, ".", "_")))
		}
	}
}

func TestDefaultsMetrics(t *testing.T) {
	t.Cleanup(func() { viper.Reset() })

	cfg := loadFromEnv(t)
	if cfg.Metrics == nil {
		t.Fatal("expected metrics config from defaults")
	}
	if cfg.Metrics.Enabled {
		t.Error("metrics must be off by default")
	}
	if cfg.Metrics.Host != "0.0.0.0" {
		t.Errorf("metrics host default: got %q, want 0.0.0.0", cfg.Metrics.Host)
	}
	if cfg.Metrics.Port != 9464 {
		t.Errorf("metrics port default: got %d, want 9464", cfg.Metrics.Port)
	}
	if cfg.Metrics.Path != "/metrics" {
		t.Errorf("metrics path default: got %q, want /metrics", cfg.Metrics.Path)
	}
}

// Every listener must have its own default port, so enabling any set of
// modules never fails with "address already in use".
func TestDefaultPortsDistinct(t *testing.T) {
	t.Cleanup(func() { viper.Reset() })

	cfg := loadFromEnv(t)
	seen := map[int]string{}
	for _, l := range []struct {
		name string
		port int
	}{
		{"http", cfg.HTTP.Port},
		{"grpc", cfg.GRPC.Port},
		{"websocket", cfg.WebSocket.Port},
		{"health", cfg.Health.Port},
		{"metrics", cfg.Metrics.Port},
	} {
		if other, ok := seen[l.port]; ok {
			t.Errorf("%s and %s both default to port %d", l.name, other, l.port)
		}
		seen[l.port] = l.name
	}
}
