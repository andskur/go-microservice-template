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
// env key replacer and AutomaticEnv, then Unmarshal.
func loadFromEnv(t *testing.T) *Scheme {
	t.Helper()
	t.Cleanup(func() { viper.Reset() })
	viper.Reset()
	setDefaults()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	var cfg Scheme
	if err := viper.Unmarshal(&cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return &cfg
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
