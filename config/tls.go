package config

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/viper"
)

// DefaultTLSReloadInterval is the default for tls.reload_interval: the longest
// time between two checks of the certificate, key and CA files.
const DefaultTLSReloadInterval = "30s"

// grpcServerTLSKey is the config key of the gRPC server's TLS block.
const grpcServerTLSKey = "grpc.tls"

// clientTLSDefaults are the TLS keys and defaults of a gRPC client: of every
// named client (as `grpc_clients.<name>.tls.*`, see grpcClientDefaults) and of
// the deprecated single `grpc_client`. TLS is off (plaintext).
// require_client_cert is server-only and therefore not a client key.
var clientTLSDefaults = map[string]any{
	"enabled":         false,
	"cert_file":       "",
	"key_file":        "",
	"ca_file":         "",
	"server_name":     "",
	"reload_interval": DefaultTLSReloadInterval,
}

// grpcServerTLSDefaults are the gRPC server's TLS keys and defaults: the client
// keys without server_name (client-only), plus require_client_cert, true by
// default, so an enabled server requires client certificates (mTLS).
var grpcServerTLSDefaults = func() map[string]any {
	out := withTLSDefaults(map[string]any{"require_client_cert": true}, "", clientTLSDefaults)
	delete(out, "server_name")
	return out
}()

// withTLSDefaults returns a copy of base plus every TLS default under prefix.
func withTLSDefaults(base map[string]any, prefix string, tlsDefaults map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(tlsDefaults))
	for key, value := range base {
		out[key] = value
	}
	for key, value := range tlsDefaults {
		out[prefix+key] = value
	}
	return out
}

// setTLSDefaults registers defaults under prefix (e.g. "grpc.tls"). Viper only
// resolves env vars for known keys, so this also makes GRPC_TLS_* work.
func setTLSDefaults(prefix string, defaults map[string]any) {
	for key, value := range defaults {
		viper.SetDefault(prefix+"."+key, value)
	}
}

// tlsKeyScopes are the TLS blocks outside grpc_clients (whose tls.* keys are
// checked by RegisterGRPCClients): config key, env prefix and allowed fields.
var tlsKeyScopes = []struct {
	fields    map[string]any
	key       string
	envPrefix string
	what      string
}{
	{key: grpcServerTLSKey, envPrefix: "GRPC_TLS_", fields: grpcServerTLSDefaults, what: "gRPC server TLS"},
	{key: "grpc_client.tls", envPrefix: "GRPC_CLIENT_TLS_", fields: clientTLSDefaults, what: "gRPC client TLS"},
}

// ValidateTLSKeys rejects unknown keys under grpc.tls and grpc_client.tls, in
// the config file and in env (GRPC_TLS_*, GRPC_CLIENT_TLS_*), so a typo or a
// field of the other side (server_name on the server, require_client_cert on
// a client) is a startup error instead of being ignored silently. Viper does
// not see env vars for unknown keys, so they are read from environ (usually
// os.Environ()), as RegisterGRPCClients does. Call it after the config file is
// read.
func ValidateTLSKeys(environ []string) error {
	for _, scope := range tlsKeyScopes {
		fields := sortedFields(scope.fields)
		prefix := scope.key + "."
		for _, key := range viper.AllKeys() {
			field, ok := strings.CutPrefix(key, prefix)
			if !ok {
				if key == scope.key {
					return fmt.Errorf("config %s: must be a map of TLS settings", key)
				}
				continue
			}
			if _, known := scope.fields[field]; !known {
				return fmt.Errorf("config %s: unknown %s setting (fields: %s)", key, scope.what, strings.Join(fields, ", "))
			}
		}

		for _, kv := range environ {
			key, _, _ := strings.Cut(kv, "=")
			field, ok := strings.CutPrefix(key, scope.envPrefix)
			if !ok {
				continue
			}
			if _, known := scope.fields[strings.ToLower(field)]; !known {
				return fmt.Errorf("env %s: unknown %s setting (want %s<FIELD>, FIELD one of %s)",
					key, scope.what, scope.envPrefix, strings.ToUpper(strings.Join(fields, ", ")))
			}
		}
	}
	return nil
}

func sortedFields(m map[string]any) []string {
	fields := make([]string, 0, len(m))
	for f := range m {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	return fields
}
