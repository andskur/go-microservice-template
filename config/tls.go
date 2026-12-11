package config

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/viper"
)

// defaultTLSReloadInterval is the default max interval between TLS file checks.
const defaultTLSReloadInterval = "30s"

// grpcServerTLSDefaults are the fields (and defaults) of the gRPC server's
// `grpc.tls`. TLS is off (plaintext); when enabled the server requires client
// certificates (mTLS) by default. server_name is a client-only field.
var grpcServerTLSDefaults = tlsDefaults("require_client_cert", true)

// grpcClientTLSDefaults are the fields (and defaults) of a gRPC client's `tls`
// (`grpc_clients.<name>.tls`, `grpc_client.tls`). require_client_cert is a
// server-only field.
var grpcClientTLSDefaults = tlsDefaults("server_name", "")

// tlsDefaults returns the TLS fields shared by servers and clients (off by
// default) plus the one side-specific field.
func tlsDefaults(sideField string, sideDefault any) map[string]any {
	return map[string]any{
		"enabled":         false,
		"cert_file":       "",
		"key_file":        "",
		"ca_file":         "",
		"reload_interval": defaultTLSReloadInterval,
		sideField:         sideDefault,
	}
}

// tlsKeyScopes are the TLS sections outside grpc_clients (which has its own
// strict check in RegisterGRPCClients): config key prefix, env prefix, fields.
var tlsKeyScopes = []struct {
	fields    map[string]any
	keyPrefix string
	envPrefix string
}{
	{keyPrefix: "grpc.tls.", envPrefix: "GRPC_TLS_", fields: grpcServerTLSDefaults},
	{keyPrefix: "grpc_client.tls.", envPrefix: "GRPC_CLIENT_TLS_", fields: grpcClientTLSDefaults},
}

func setGRPCServerTLSDefaults() {
	for field, value := range grpcServerTLSDefaults {
		viper.SetDefault("grpc.tls."+field, value)
	}
}

func setGRPCClientTLSDefaults(prefix string) {
	for field, value := range grpcClientTLSDefaults {
		viper.SetDefault(prefix+".tls."+field, value)
	}
}

// ValidateTLSKeys rejects unknown keys under `grpc.tls` and `grpc_client.tls`,
// in the config file and in env (GRPC_TLS_*, GRPC_CLIENT_TLS_*), so a typo or
// a field of the other side (server_name on the server, require_client_cert on
// a client) is a startup error instead of being silently ignored. Named
// clients (`grpc_clients.<name>.tls`) are checked by RegisterGRPCClients.
// Call it after the config file is read; environ is usually os.Environ().
func ValidateTLSKeys(environ []string) error {
	for _, scope := range tlsKeyScopes {
		for _, key := range viper.AllKeys() {
			field, ok := strings.CutPrefix(key, scope.keyPrefix)
			if !ok {
				continue
			}
			if _, known := scope.fields[field]; !known {
				return fmt.Errorf("config %s: unknown TLS setting (fields: %s)",
					key, strings.Join(sortedKeys(scope.fields), ", "))
			}
		}

		for _, kv := range environ {
			key, _, _ := strings.Cut(kv, "=")
			field, ok := strings.CutPrefix(key, scope.envPrefix)
			if !ok {
				continue
			}
			if _, known := scope.fields[strings.ToLower(field)]; !known {
				return fmt.Errorf("env %s: unknown TLS setting (want %s<FIELD>, FIELD one of %s)",
					key, scope.envPrefix, strings.ToUpper(strings.Join(sortedKeys(scope.fields), ", ")))
			}
		}
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
