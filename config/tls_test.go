package config

import (
	"strings"
	"testing"
)

func TestTLS_OffByDefault(t *testing.T) {
	cfg, err := loadScheme(t, "", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	server := cfg.GRPC.TLS
	if server == nil || server.Enabled || !server.RequireClientCert || server.ReloadInterval != "30s" {
		t.Fatalf("unexpected grpc.tls defaults: %+v", server)
	}
	legacy := cfg.GRPCClient.TLS
	if legacy == nil || legacy.Enabled || legacy.RequireClientCert || legacy.ReloadInterval != "30s" {
		t.Fatalf("unexpected grpc_client.tls defaults: %+v", legacy)
	}
}

func TestTLS_NamedClientFromEnv(t *testing.T) {
	environ := setEnv(t, map[string]string{
		"GRPC_CLIENTS_WAITLIST_ADDRESS":              "waitlist:9090",
		"GRPC_CLIENTS_WAITLIST_TLS_ENABLED":          "true",
		"GRPC_CLIENTS_WAITLIST_TLS_CERT_FILE":        "/etc/tls/tls.crt",
		"GRPC_CLIENTS_WAITLIST_TLS_KEY_FILE":         "/etc/tls/tls.key",
		"GRPC_CLIENTS_WAITLIST_TLS_CA_FILE":          "/etc/tls/ca.crt",
		"GRPC_CLIENTS_WAITLIST_TLS_SERVER_NAME":      "waitlist.ns.svc",
		"GRPC_CLIENTS_WAITLIST_TLS_RELOAD_INTERVAL":  "10s",
		"GRPC_CLIENTS_ORACLE_ADDRESS":                "oracle:9090",
		"GRPC_CLIENTS_NOTIFICATIONS_TLS_ENABLED":     "true",
		"GRPC_CLIENTS_NOTIFICATIONS_TLS_SERVER_NAME": "notifications.ns.svc",
	})
	yaml := "grpc_clients:\n  notifications:\n    address: notifications:9090\n    tls:\n      ca_file: /ca.crt\n"

	cfg, err := loadScheme(t, yaml, environ)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := TLSConfig{
		Enabled: true, CertFile: "/etc/tls/tls.crt", KeyFile: "/etc/tls/tls.key", CAFile: "/etc/tls/ca.crt",
		ServerName: "waitlist.ns.svc", ReloadInterval: "10s",
	}
	if got := cfg.GRPCClients["waitlist"].TLS; got == nil || *got != want {
		t.Fatalf("waitlist tls: got %+v, want %+v", got, want)
	}

	if got := cfg.GRPCClients["oracle"].TLS; got == nil || got.Enabled || got.ReloadInterval != "30s" {
		t.Fatalf("oracle tls: expected plaintext defaults, got %+v", got)
	}

	notifications := cfg.GRPCClients["notifications"].TLS
	if notifications == nil || !notifications.Enabled || notifications.CAFile != "/ca.crt" ||
		notifications.ServerName != "notifications.ns.svc" {
		t.Fatalf("notifications tls: expected file ca_file + env enabled/server_name, got %+v", notifications)
	}
}

func TestTLS_ServerAndLegacyClientFromEnv(t *testing.T) {
	environ := setEnv(t, map[string]string{
		"GRPC_TLS_ENABLED":             "true",
		"GRPC_TLS_CERT_FILE":           "/etc/tls/tls.crt",
		"GRPC_TLS_REQUIRE_CLIENT_CERT": "false",
		"GRPC_CLIENT_ENABLED":          "true",
		"GRPC_CLIENT_ADDRESS":          "users:9090",
		"GRPC_CLIENT_TLS_ENABLED":      "true",
		"GRPC_CLIENT_TLS_SERVER_NAME":  "users.ns.svc",
	})

	cfg, err := loadScheme(t, "", environ)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	server := cfg.GRPC.TLS
	if !server.Enabled || server.CertFile != "/etc/tls/tls.crt" || server.RequireClientCert {
		t.Fatalf("grpc.tls: got %+v", server)
	}

	// The legacy single client maps to the "users" named client with its TLS settings.
	enabled, err := cfg.EnabledGRPCClients()
	if err != nil {
		t.Fatalf("EnabledGRPCClients: %v", err)
	}
	users := enabled[LegacyGRPCClientName]
	if users == nil || users.TLS == nil || !users.TLS.Enabled || users.TLS.ServerName != "users.ns.svc" {
		t.Fatalf("users (legacy) tls: got %+v", users)
	}
}

func TestValidateTLSKeys_Errors(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		want    string
		environ []string
	}{
		{
			name: "file server tls typo",
			yaml: "grpc:\n  tls:\n    cert_fle: /x\n",
			want: "config grpc.tls.cert_fle: unknown TLS setting",
		},
		{
			name: "file client-only field on the server",
			yaml: "grpc:\n  tls:\n    server_name: x\n",
			want: "config grpc.tls.server_name: unknown TLS setting",
		},
		{
			name:    "env client-only field on the server",
			environ: []string{"GRPC_TLS_SERVER_NAME=x"},
			want:    "env GRPC_TLS_SERVER_NAME: unknown TLS setting",
		},
		{
			name:    "env server tls typo",
			environ: []string{"GRPC_TLS_ENABLE=true"},
			want:    "unknown TLS setting",
		},
		{
			name: "file server-only field on the legacy client",
			yaml: "grpc_client:\n  tls:\n    require_client_cert: true\n",
			want: "config grpc_client.tls.require_client_cert: unknown TLS setting",
		},
		{
			name:    "env server-only field on the legacy client",
			environ: []string{"GRPC_CLIENT_TLS_REQUIRE_CLIENT_CERT=true"},
			want:    "env GRPC_CLIENT_TLS_REQUIRE_CLIENT_CERT: unknown TLS setting",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadScheme(t, tt.yaml, tt.environ)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected error containing %q, got %v", tt.want, err)
			}
		})
	}
}
