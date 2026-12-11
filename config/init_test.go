package config

import (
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

// loadFromEnv mirrors how cmd/root resolves config: defaults, then env vars
// named after the key with "." replaced by "_".
func loadFromEnv(t *testing.T) *Scheme {
	t.Helper()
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
