package config

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// loadScheme mirrors cmd/root initializeConfig: defaults, optional YAML file,
// env (AutomaticEnv with "." -> "_"), named client registration, Unmarshal.
func loadScheme(t *testing.T, yaml string, environ []string) (*Scheme, error) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	setDefaults()

	if yaml != "" {
		viper.SetConfigType("yaml")
		if err := viper.ReadConfig(strings.NewReader(yaml)); err != nil {
			t.Fatalf("read yaml: %v", err)
		}
	}

	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()
	viper.AllowEmptyEnv(true)

	if err := RegisterGRPCClients(environ); err != nil {
		return nil, err
	}

	cfg := &Scheme{}
	if err := viper.Unmarshal(cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return cfg, nil
}

// setEnv sets the variables for the test and returns them in environ form.
func setEnv(t *testing.T, kv map[string]string) []string {
	t.Helper()
	environ := make([]string, 0, len(kv))
	for k, v := range kv {
		t.Setenv(k, v)
		environ = append(environ, k+"="+v)
	}
	return environ
}

func TestGRPCClients_NoneByDefault(t *testing.T) {
	cfg, err := loadScheme(t, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.GRPCClients) != 0 {
		t.Fatalf("expected no named clients, got %v", cfg.GRPCClients)
	}
	enabled, err := cfg.EnabledGRPCClients()
	if err != nil {
		t.Fatalf("EnabledGRPCClients: %v", err)
	}
	if len(enabled) != 0 {
		t.Fatalf("expected no enabled clients by default, got %v", enabled)
	}
}

func TestGRPCClients_FromEnvOnly(t *testing.T) {
	environ := setEnv(t, map[string]string{
		"GRPC_CLIENTS_WAITLIST_ADDRESS":                          "waitlist:9090",
		"GRPC_CLIENTS_ORACLE_ADDRESS":                            "oracle:9090",
		"GRPC_CLIENTS_ORACLE_TIMEOUT":                            "5s",
		"GRPC_CLIENTS_ORACLE_KEEP_ALIVE_TIME":                    "20s",
		"GRPC_CLIENTS_ORACLE_KEEP_ALIVE_TIMEOUT":                 "2s",
		"GRPC_CLIENTS_USER_PROFILE_ADDRESS":                      "profile:9090",
		"GRPC_CLIENTS_USER_PROFILE_ENABLED":                      "false",
		"GRPC_CLIENTS_WAITLIST_KEEP_ALIVE_PERMIT_WITHOUT_STREAM": "false",
	})

	cfg, err := loadScheme(t, "", environ)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(cfg.GRPCClients) != 3 {
		t.Fatalf("expected 3 named clients, got %d: %v", len(cfg.GRPCClients), cfg.GRPCClients)
	}

	waitlist := cfg.GRPCClients["waitlist"]
	if waitlist == nil || waitlist.Address != "waitlist:9090" || !waitlist.Enabled {
		t.Fatalf("waitlist: got %+v", waitlist)
	}
	if waitlist.Timeout != "30s" || waitlist.KeepAlive == nil || waitlist.KeepAlive.Time != "10s" ||
		waitlist.KeepAlive.Timeout != "1s" || waitlist.KeepAlive.PermitWithoutStream {
		t.Fatalf("waitlist: expected defaults + permit_without_stream=false, got %+v / %+v", waitlist, waitlist.KeepAlive)
	}

	oracle := cfg.GRPCClients["oracle"]
	if oracle == nil || oracle.Address != "oracle:9090" || oracle.Timeout != "5s" ||
		oracle.KeepAlive.Time != "20s" || oracle.KeepAlive.Timeout != "2s" || !oracle.KeepAlive.PermitWithoutStream {
		t.Fatalf("oracle: got %+v / %+v", oracle, oracle.KeepAlive)
	}

	profile := cfg.GRPCClients["user_profile"]
	if profile == nil || profile.Enabled {
		t.Fatalf("user_profile: expected declared but disabled, got %+v", profile)
	}

	enabled, err := cfg.EnabledGRPCClients()
	if err != nil {
		t.Fatalf("EnabledGRPCClients: %v", err)
	}
	if len(enabled) != 2 || enabled["waitlist"] == nil || enabled["oracle"] == nil {
		t.Fatalf("expected waitlist and oracle enabled, got %v", enabled)
	}
}

func TestGRPCClients_FileAndEnvOverride(t *testing.T) {
	yaml := `
grpc_clients:
  notifications:
    address: notifications:9090
    timeout: 3s
  waitlist:
    address: waitlist:9090
    keep_alive:
      time: 30s
`
	environ := setEnv(t, map[string]string{
		"GRPC_CLIENTS_NOTIFICATIONS_ADDRESS": "notifications.staging:9090",
		"GRPC_CLIENTS_WAITLIST_TIMEOUT":      "7s",
	})

	cfg, err := loadScheme(t, yaml, environ)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	notifications := cfg.GRPCClients["notifications"]
	if notifications == nil || notifications.Address != "notifications.staging:9090" ||
		notifications.Timeout != "3s" || !notifications.Enabled {
		t.Fatalf("notifications: env should override file address, got %+v", notifications)
	}

	waitlist := cfg.GRPCClients["waitlist"]
	if waitlist == nil || waitlist.Timeout != "7s" || waitlist.KeepAlive.Time != "30s" ||
		waitlist.KeepAlive.Timeout != "1s" {
		t.Fatalf("waitlist: expected env timeout, file keep_alive.time, default keep_alive.timeout, got %+v / %+v",
			waitlist, waitlist.KeepAlive)
	}
}

func TestRegisterGRPCClients_Errors(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		want    string
		environ []string
	}{
		{
			name:    "unknown env field",
			environ: []string{"GRPC_CLIENTS_WAITLIST_ADDR=waitlist:9090"},
			want:    "unknown gRPC client setting",
		},
		{
			name:    "env field without name",
			environ: []string{"GRPC_CLIENTS_ADDRESS=x:1"},
			want:    "unknown gRPC client setting",
		},
		{
			name:    "env name starting with digit",
			environ: []string{"GRPC_CLIENTS_1WAITLIST_ADDRESS=x:1"},
			want:    "must match",
		},
		{
			name:    "env name ending in _keep_alive",
			environ: []string{"GRPC_CLIENTS_PEER_KEEP_ALIVE_ADDRESS=x:1"},
			want:    "must not end in",
		},
		{
			name: "file name with dash",
			yaml: "grpc_clients:\n  user-service:\n    address: x:1\n",
			want: "must match",
		},
		{
			name: "file field typo",
			yaml: "grpc_clients:\n  waitlist:\n    address: x:1\n    timout: 5s\n",
			want: "config grpc_clients.waitlist.timout: unknown gRPC client setting",
		},
		{
			name: "file nested field typo",
			yaml: "grpc_clients:\n  waitlist:\n    address: x:1\n    keep_alive:\n      tme: 5s\n",
			want: "config grpc_clients.waitlist.keep_alive.tme: unknown gRPC client setting",
		},
		{
			name: "file unknown tls field",
			yaml: "grpc_clients:\n  waitlist:\n    address: x:1\n    tls:\n      enabled: true\n      bogus: x\n",
			want: "config grpc_clients.waitlist.tls.bogus: unknown gRPC client setting",
		},
		{
			name: "file server-only tls field on a client",
			yaml: "grpc_clients:\n  waitlist:\n    address: x:1\n    tls:\n      require_client_cert: true\n",
			want: "config grpc_clients.waitlist.tls.require_client_cert: unknown gRPC client setting",
		},
		{
			name: "file tls without a map",
			yaml: "grpc_clients:\n  waitlist:\n    address: x:1\n    tls: true\n",
			want: "config grpc_clients.waitlist.tls: unknown gRPC client setting",
		},
		{
			name: "file name ending in _tls",
			yaml: "grpc_clients:\n  peer_tls:\n    address: x:1\n",
			want: "must not end in \"_tls\"",
		},
		{
			name:    "env unknown tls field",
			environ: []string{"GRPC_CLIENTS_WAITLIST_TLS_BOGUS=x"},
			want:    "env GRPC_CLIENTS_WAITLIST_TLS_BOGUS: unknown gRPC client setting",
		},
		{
			name:    "env server-only tls field on a client",
			environ: []string{"GRPC_CLIENTS_WAITLIST_TLS_REQUIRE_CLIENT_CERT=true"},
			want:    "unknown gRPC client setting",
		},
		{
			name:    "env name ending in _tls",
			environ: []string{"GRPC_CLIENTS_PEER_TLS_ADDRESS=x:1"},
			want:    "must not end in \"_tls\"",
		},
		{
			name: "file client without a map",
			yaml: "grpc_clients:\n  waitlist: x:1\n",
			want: "unknown gRPC client setting",
		},
		{
			name: "file client as an empty map",
			yaml: "grpc_clients:\n  oracle: {}\n",
			want: `grpc client "oracle": address is required`,
		},
		{
			name: "file client with no value",
			yaml: "grpc_clients:\n  oracle:\n",
			want: `grpc client "oracle": address is required`,
		},
		{
			name: "file name ending in _keep_alive",
			yaml: "grpc_clients:\n  peer_keep_alive:\n    address: x:1\n",
			want: "must not end in",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadScheme(t, tt.yaml, tt.environ)
			if err == nil {
				_, err = cfg.EnabledGRPCClients()
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected error containing %q, got %v", tt.want, err)
			}
		})
	}
}

func TestGRPCClientNameFromEnv(t *testing.T) {
	tests := []struct {
		rest string
		name string
		ok   bool
	}{
		{"WAITLIST_ADDRESS", "waitlist", true},
		{"WAITLIST_TIMEOUT", "waitlist", true},
		{"WAITLIST_ENABLED", "waitlist", true},
		{"WAITLIST_KEEP_ALIVE_TIME", "waitlist", true},
		{"WAITLIST_KEEP_ALIVE_TIMEOUT", "waitlist", true},
		{"WAITLIST_KEEP_ALIVE_PERMIT_WITHOUT_STREAM", "waitlist", true},
		{"WAITLIST_TLS_ENABLED", "waitlist", true},
		{"WAITLIST_TLS_CERT_FILE", "waitlist", true},
		{"WAITLIST_TLS_KEY_FILE", "waitlist", true},
		{"WAITLIST_TLS_CA_FILE", "waitlist", true},
		{"WAITLIST_TLS_SERVER_NAME", "waitlist", true},
		{"WAITLIST_TLS_RELOAD_INTERVAL", "waitlist", true},
		{"WAITLIST_TLS_BOGUS", "", false},
		{"USER_PROFILE_ADDRESS", "user_profile", true},
		{"ADDRESS", "", false},
		{"WAITLIST_PORT", "", false},
		{"", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.rest, func(t *testing.T) {
			name, ok := grpcClientNameFromEnv(tt.rest)
			if name != tt.name || ok != tt.ok {
				t.Fatalf("grpcClientNameFromEnv(%q) = %q, %v; want %q, %v", tt.rest, name, ok, tt.name, tt.ok)
			}
		})
	}
}

func TestEnabledGRPCClients(t *testing.T) {
	legacy := &GRPCClientConfig{Enabled: true, Address: "legacy:9090"}

	tests := []struct {
		scheme  *Scheme
		want    map[string]string // name -> address
		name    string
		wantErr string
	}{
		{
			name:   "legacy client maps to users",
			scheme: &Scheme{GRPCClient: legacy},
			want:   map[string]string{LegacyGRPCClientName: "legacy:9090"},
		},
		{
			name:   "disabled legacy client is ignored",
			scheme: &Scheme{GRPCClient: &GRPCClientConfig{Address: "legacy:9090"}},
			want:   map[string]string{},
		},
		{
			name: "named users client wins over legacy",
			scheme: &Scheme{
				GRPCClient:  legacy,
				GRPCClients: map[string]*GRPCClientConfig{"users": {Enabled: true, Address: "users:9090"}},
			},
			want: map[string]string{"users": "users:9090"},
		},
		{
			name: "legacy and other named clients together",
			scheme: &Scheme{
				GRPCClient:  legacy,
				GRPCClients: map[string]*GRPCClientConfig{"oracle": {Enabled: true, Address: "oracle:9090"}},
			},
			want: map[string]string{"users": "legacy:9090", "oracle": "oracle:9090"},
		},
		{
			name: "disabled and nil named clients are skipped",
			scheme: &Scheme{GRPCClients: map[string]*GRPCClientConfig{
				"oracle": {Address: "oracle:9090"},
				"nil":    nil,
			}},
			want: map[string]string{},
		},
		{
			name: "enabled client without address",
			scheme: &Scheme{GRPCClients: map[string]*GRPCClientConfig{
				"oracle": {Enabled: true},
			}},
			wantErr: "address is required",
		},
		{
			name:    "enabled legacy client without address",
			scheme:  &Scheme{GRPCClient: &GRPCClientConfig{Enabled: true}},
			wantErr: "address is required",
		},
		{
			name: "invalid name",
			scheme: &Scheme{GRPCClients: map[string]*GRPCClientConfig{
				"Oracle": {Enabled: true, Address: "oracle:9090"},
			}},
			wantErr: "must match",
		},
		{
			name: "name ending in _keep_alive",
			scheme: &Scheme{GRPCClients: map[string]*GRPCClientConfig{
				"peer_keep_alive": {Enabled: true, Address: "peer:9090"},
			}},
			wantErr: "must not end in",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.scheme.EnabledGRPCClients()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d clients, want %d: %v", len(got), len(tt.want), got)
			}
			for name, addr := range tt.want {
				if got[name] == nil || got[name].Address != addr {
					t.Fatalf("client %q: got %+v, want address %q", name, got[name], addr)
				}
			}
		})
	}
}

func TestGRPCClients_TLSFromFileAndEnv(t *testing.T) {
	yaml := `
grpc:
  tls:
    enabled: true
    cert_file: /etc/tls/tls.crt
grpc_clients:
  oracle:
    address: oracle:9090
    tls:
      enabled: true
      ca_file: /etc/tls/ca.crt
      server_name: oracle.staging-cherrychef.svc
  plain:
    address: plain:9090
`
	environ := setEnv(t, map[string]string{
		"GRPC_CLIENTS_ORACLE_TLS_CERT_FILE":       "/etc/tls/tls.crt",
		"GRPC_CLIENTS_ORACLE_TLS_KEY_FILE":        "/etc/tls/tls.key",
		"GRPC_CLIENTS_ORACLE_TLS_RELOAD_INTERVAL": "10s",
		"GRPC_CLIENTS_WAITLIST_ADDRESS":           "waitlist:9090",
		"GRPC_CLIENTS_WAITLIST_TLS_ENABLED":       "true",
		"GRPC_CLIENTS_WAITLIST_TLS_CA_FILE":       "/etc/tls/ca.crt",
		"GRPC_CLIENTS_WAITLIST_TLS_SERVER_NAME":   "waitlist.staging-cherrychef.svc",
		"GRPC_TLS_KEY_FILE":                       "/etc/tls/tls.key",
		"GRPC_CLIENT_TLS_CA_FILE":                 "/etc/tls/legacy-ca.crt",
	})

	cfg, err := loadScheme(t, yaml, environ)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	server := cfg.GRPC.TLS
	if server == nil || !server.Enabled || !server.RequireClientCert || server.CertFile != "/etc/tls/tls.crt" ||
		server.KeyFile != "/etc/tls/tls.key" || server.ReloadInterval != DefaultTLSReloadInterval {
		t.Fatalf("grpc.tls: got %+v", server)
	}

	oracle := cfg.GRPCClients["oracle"].TLS
	if oracle == nil || !oracle.Enabled || oracle.CAFile != "/etc/tls/ca.crt" ||
		oracle.ServerName != "oracle.staging-cherrychef.svc" || oracle.CertFile != "/etc/tls/tls.crt" ||
		oracle.KeyFile != "/etc/tls/tls.key" || oracle.ReloadInterval != "10s" || oracle.RequireClientCert {
		t.Fatalf("oracle tls (file + env): got %+v", oracle)
	}

	waitlist := cfg.GRPCClients["waitlist"].TLS
	if waitlist == nil || !waitlist.Enabled || waitlist.CAFile != "/etc/tls/ca.crt" ||
		waitlist.ServerName != "waitlist.staging-cherrychef.svc" || waitlist.ReloadInterval != DefaultTLSReloadInterval {
		t.Fatalf("waitlist tls (env only): got %+v", waitlist)
	}

	plain := cfg.GRPCClients["plain"].TLS
	if plain == nil || plain.Enabled || plain.ReloadInterval != DefaultTLSReloadInterval {
		t.Fatalf("plain tls: expected defaults (disabled), got %+v", plain)
	}

	legacy := cfg.GRPCClient.TLS
	if legacy == nil || legacy.Enabled || legacy.CAFile != "/etc/tls/legacy-ca.crt" {
		t.Fatalf("grpc_client.tls: got %+v", legacy)
	}
}

func TestValidateTLSKeys(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		want    string
		environ []string
	}{
		{name: "no tls block"},
		{name: "valid server keys", yaml: "grpc:\n  tls:\n    enabled: true\n    cert_file: a\n    key_file: b\n" +
			"    ca_file: c\n    require_client_cert: false\n    reload_interval: 0s\n"},
		{name: "valid legacy client keys", yaml: "grpc_client:\n  tls:\n    enabled: true\n    server_name: x\n"},
		{name: "valid env", environ: []string{
			"GRPC_TLS_CA_FILE=/ca.pem", "GRPC_TLS_REQUIRE_CLIENT_CERT=true", "GRPC_CLIENT_TLS_SERVER_NAME=users",
		}},
		{name: "unknown server key", yaml: "grpc:\n  tls:\n    enabled: true\n    cert_fle: a\n",
			want: "config grpc.tls.cert_fle: unknown gRPC server TLS setting"},
		{name: "client-only server_name on the server", yaml: "grpc:\n  tls:\n    server_name: x\n",
			want: "config grpc.tls.server_name: unknown gRPC server TLS setting"},
		{name: "unknown legacy client key", yaml: "grpc_client:\n  tls:\n    bogus: x\n",
			want: "config grpc_client.tls.bogus: unknown gRPC client TLS setting"},
		{name: "server-only key on the legacy client", yaml: "grpc_client:\n  tls:\n    require_client_cert: true\n",
			want: "config grpc_client.tls.require_client_cert: unknown gRPC client TLS setting"},
		{name: "server env typo", environ: []string{"GRPC_TLS_CA_FILEE=/ca.pem"},
			want: "env GRPC_TLS_CA_FILEE: unknown gRPC server TLS setting"},
		{name: "server env with a client-only field", environ: []string{"GRPC_TLS_SERVER_NAME=svc"},
			want: "env GRPC_TLS_SERVER_NAME: unknown gRPC server TLS setting"},
		{name: "legacy client env typo", environ: []string{"GRPC_CLIENT_TLS_BOGUS=x"},
			want: "env GRPC_CLIENT_TLS_BOGUS: unknown gRPC client TLS setting"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := loadScheme(t, tt.yaml, nil); err != nil {
				t.Fatalf("loadScheme: %v", err)
			}
			err := ValidateTLSKeys(tt.environ)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected error containing %q, got %v", tt.want, err)
			}
		})
	}
}
