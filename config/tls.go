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

// CheckGRPCServerTLSKeys rejects keys under grpc.tls in the config file that
// are not server TLS settings, such as a typo or the client-only server_name,
// which would otherwise be ignored silently. Call it after the config file is
// read. Env vars for unknown keys are not seen by viper, so they cannot be checked.
func CheckGRPCServerTLSKeys() error {
	prefix := grpcServerTLSKey + "."
	for _, key := range viper.AllKeys() {
		field, ok := strings.CutPrefix(key, prefix)
		if !ok {
			if key == grpcServerTLSKey {
				return fmt.Errorf("config %s: must be a map of TLS settings", key)
			}
			continue
		}
		if _, known := grpcServerTLSDefaults[field]; !known {
			fields := make([]string, 0, len(grpcServerTLSDefaults))
			for f := range grpcServerTLSDefaults {
				fields = append(fields, f)
			}
			sort.Strings(fields)
			return fmt.Errorf("config %s: unknown gRPC server TLS setting (fields: %s)", key, strings.Join(fields, ", "))
		}
	}
	return nil
}
