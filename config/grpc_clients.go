package config

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/viper"
)

// GRPCClientNamesEnv is the env var listing named gRPC clients (comma or space
// separated), for env-only configuration: GRPC_CLIENT_NAMES=billing,inventory
// together with GRPC_CLIENTS_BILLING_ADDRESS=billing:9090, etc.
//
// Viper cannot discover map keys from env vars alone, so names must be declared
// either here or as keys under grpc_clients in the config file. It is not
// called GRPC_CLIENTS because viper treats an env var set on a parent key as
// shadowing every grpc_clients.* key.
const GRPCClientNamesEnv = "GRPC_CLIENT_NAMES"

// grpcClientsKey is the viper key holding named gRPC client settings.
const grpcClientsKey = "grpc_clients"

// clientNameRe restricts names to what maps cleanly onto env var names.
var clientNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// GRPCClientNames returns the sorted, de-duplicated names of the named gRPC
// clients declared in the config file (keys of grpc_clients) or in the
// GRPC_CLIENT_NAMES env var. Names are lowercased; invalid names are an error.
func GRPCClientNames() ([]string, error) {
	seen := map[string]struct{}{}

	prefix := grpcClientsKey + "."
	for _, key := range viper.AllKeys() {
		if rest, ok := strings.CutPrefix(key, prefix); ok {
			name, _, _ := strings.Cut(rest, ".")
			seen[name] = struct{}{}
		}
	}

	fields := strings.FieldsFunc(os.Getenv(GRPCClientNamesEnv), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	for _, name := range fields {
		seen[strings.ToLower(name)] = struct{}{}
	}

	names := make([]string, 0, len(seen))
	for name := range seen {
		if !clientNameRe.MatchString(name) {
			return nil, fmt.Errorf("invalid grpc client name %q: use lowercase letters, digits and underscores", name)
		}
		names = append(names, name)
	}
	sort.Strings(names)

	return names, nil
}

// RegisterGRPCClientDefaults registers per-client defaults for every declared
// named gRPC client, so that config file values, env overrides
// (GRPC_CLIENTS_<NAME>_<FIELD>) and defaults all reach viper.Unmarshal.
// Call it after the config file is read and before unmarshalling.
func RegisterGRPCClientDefaults() error {
	names, err := GRPCClientNames()
	if err != nil {
		return err
	}

	for _, name := range names {
		prefix := grpcClientsKey + "." + name
		// No default address (required), but the key must be known to viper
		// so that GRPC_CLIENTS_<NAME>_ADDRESS reaches Unmarshal.
		viper.SetDefault(prefix+".address", "")
		setGRPCClientDefaults(prefix, true)
	}

	return nil
}

// setGRPCClientDefaults sets the defaults shared by grpc_client and every
// grpc_clients.<name> entry under the given key prefix.
func setGRPCClientDefaults(prefix string, enabled bool) {
	viper.SetDefault(prefix+".enabled", enabled)
	viper.SetDefault(prefix+".timeout", "30s")
	viper.SetDefault(prefix+".keep_alive.time", "10s")
	viper.SetDefault(prefix+".keep_alive.timeout", "1s")
	viper.SetDefault(prefix+".keep_alive.permit_without_stream", true)
	setTLSDefaults(prefix+".tls", false)
}

// setTLSDefaults sets TLS defaults under the given key prefix (e.g. "grpc.tls").
// TLS is off (plaintext). When enabled, servers require client certificates
// (mTLS) by default; server_name only applies to clients.
func setTLSDefaults(prefix string, server bool) {
	viper.SetDefault(prefix+".enabled", false)
	viper.SetDefault(prefix+".cert_file", "")
	viper.SetDefault(prefix+".key_file", "")
	viper.SetDefault(prefix+".ca_file", "")
	if server {
		viper.SetDefault(prefix+".require_client_cert", true)
	} else {
		viper.SetDefault(prefix+".server_name", "")
	}
	viper.SetDefault(prefix+".reload_interval", "30s")
}
