package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// resetViperWithEnv resets viper and enables env lookups like cmd/root does.
func resetViperWithEnv(t *testing.T) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	setDefaults()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()
}

func TestGRPCClientNames(t *testing.T) {
	tests := []struct {
		name    string
		file    map[string]any
		env     string
		want    []string
		wantErr bool
	}{
		{name: "none", want: []string{}},
		{
			name: "from config file",
			file: map[string]any{"grpc_clients": map[string]any{
				"billing": map[string]any{"address": "billing:9090"},
				"auth":    map[string]any{"address": "auth:9090"},
			}},
			want: []string{"auth", "billing"},
		},
		{name: "from env", env: "Billing, inventory,billing", want: []string{"billing", "inventory"}},
		{
			name: "file and env merged",
			file: map[string]any{"grpc_clients": map[string]any{"auth": map[string]any{"address": "a:1"}}},
			env:  "billing",
			want: []string{"auth", "billing"},
		},
		{name: "invalid name", env: "my-service", wantErr: true},
		{name: "leading digit", env: "1svc", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViperWithEnv(t)
			t.Setenv(GRPCClientNamesEnv, tt.env)
			if tt.file != nil {
				if err := viper.MergeConfigMap(tt.file); err != nil {
					t.Fatalf("merge config: %v", err)
				}
			}

			got, err := GRPCClientNames()
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("names = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRegisterGRPCClientDefaults_EnvOnly(t *testing.T) {
	resetViperWithEnv(t)
	t.Setenv(GRPCClientNamesEnv, "billing,inventory")
	t.Setenv("GRPC_CLIENTS_BILLING_ADDRESS", "billing:9090")
	t.Setenv("GRPC_CLIENTS_BILLING_TIMEOUT", "5s")
	t.Setenv("GRPC_CLIENTS_BILLING_KEEP_ALIVE_TIME", "20s")
	t.Setenv("GRPC_CLIENTS_INVENTORY_ADDRESS", "inventory:9090")
	t.Setenv("GRPC_CLIENTS_INVENTORY_ENABLED", "false")

	if err := RegisterGRPCClientDefaults(); err != nil {
		t.Fatalf("RegisterGRPCClientDefaults: %v", err)
	}

	var cfg Scheme
	if err := viper.Unmarshal(&cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	billing := cfg.GRPCClients["billing"]
	if billing == nil {
		t.Fatalf("billing client missing: %+v", cfg.GRPCClients)
	}
	if billing.Address != "billing:9090" || billing.Timeout != "5s" || !billing.Enabled {
		t.Fatalf("unexpected billing config: %+v", billing)
	}
	if billing.KeepAlive == nil || billing.KeepAlive.Time != "20s" || billing.KeepAlive.Timeout != "1s" ||
		!billing.KeepAlive.PermitWithoutStream {
		t.Fatalf("unexpected billing keep-alive: %+v", billing.KeepAlive)
	}

	inventory := cfg.GRPCClients["inventory"]
	if inventory == nil || inventory.Enabled || inventory.Address != "inventory:9090" {
		t.Fatalf("unexpected inventory config: %+v", inventory)
	}

	// The single grpc_client keeps its own defaults.
	if cfg.GRPCClient == nil || cfg.GRPCClient.Enabled || cfg.GRPCClient.Address != "localhost:9090" {
		t.Fatalf("unexpected grpc_client config: %+v", cfg.GRPCClient)
	}
}

func TestRegisterGRPCClientDefaults_FileWithEnvOverride(t *testing.T) {
	resetViperWithEnv(t)
	t.Setenv(GRPCClientNamesEnv, "")
	if err := viper.MergeConfigMap(map[string]any{"grpc_clients": map[string]any{
		"auth": map[string]any{"address": "auth:9090", "timeout": "2s"},
	}}); err != nil {
		t.Fatalf("merge config: %v", err)
	}
	t.Setenv("GRPC_CLIENTS_AUTH_ADDRESS", "auth.prod:9090")

	if err := RegisterGRPCClientDefaults(); err != nil {
		t.Fatalf("RegisterGRPCClientDefaults: %v", err)
	}

	var cfg Scheme
	if err := viper.Unmarshal(&cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	auth := cfg.GRPCClients["auth"]
	if auth == nil || auth.Address != "auth.prod:9090" || auth.Timeout != "2s" || !auth.Enabled {
		t.Fatalf("unexpected auth config: %+v", auth)
	}
	if auth.KeepAlive == nil || auth.KeepAlive.Time != "10s" {
		t.Fatalf("expected keep-alive defaults, got %+v", auth.KeepAlive)
	}
}

func TestTLSDefaultsAndEnv(t *testing.T) {
	resetViperWithEnv(t)
	t.Setenv(GRPCClientNamesEnv, "billing")
	t.Setenv("GRPC_CLIENTS_BILLING_ADDRESS", "billing:9090")
	t.Setenv("GRPC_CLIENTS_BILLING_TLS_ENABLED", "true")
	t.Setenv("GRPC_CLIENTS_BILLING_TLS_CA_FILE", "/etc/tls/ca.crt")
	t.Setenv("GRPC_TLS_CERT_FILE", "/etc/tls/tls.crt")

	if err := RegisterGRPCClientDefaults(); err != nil {
		t.Fatalf("RegisterGRPCClientDefaults: %v", err)
	}

	var cfg Scheme
	if err := viper.Unmarshal(&cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	server := cfg.GRPC.TLS
	if server == nil || server.Enabled || !server.RequireClientCert || server.ReloadInterval != "30s" ||
		server.CertFile != "/etc/tls/tls.crt" {
		t.Fatalf("unexpected grpc.tls: %+v", server)
	}
	if single := cfg.GRPCClient.TLS; single == nil || single.Enabled || single.RequireClientCert {
		t.Fatalf("unexpected grpc_client.tls: %+v", single)
	}
	billing := cfg.GRPCClients["billing"].TLS
	if billing == nil || !billing.Enabled || billing.CAFile != "/etc/tls/ca.crt" || billing.ReloadInterval != "30s" {
		t.Fatalf("unexpected grpc_clients.billing.tls: %+v", billing)
	}
}

func TestGRPCClientsOffByDefault(t *testing.T) {
	resetViperWithEnv(t)
	t.Setenv(GRPCClientNamesEnv, "")

	if err := RegisterGRPCClientDefaults(); err != nil {
		t.Fatalf("RegisterGRPCClientDefaults: %v", err)
	}

	var cfg Scheme
	if err := viper.Unmarshal(&cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(cfg.GRPCClients) != 0 {
		t.Fatalf("expected no named clients by default, got %+v", cfg.GRPCClients)
	}
}
