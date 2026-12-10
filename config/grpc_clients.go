package config

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/viper"
)

const (
	// GRPCClientsKey is the config key that holds the named gRPC clients.
	GRPCClientsKey = "grpc_clients"

	// LegacyGRPCClientName is the name the deprecated single `grpc_client` is
	// registered under. The bundled HTTP example looks up this client.
	LegacyGRPCClientName = "users"

	grpcClientsEnvPrefix = "GRPC_CLIENTS_"
)

// grpcClientNameRe restricts client names to what survives the env mapping
// (`grpc_clients.<name>.address` <-> `GRPC_CLIENTS_<NAME>_ADDRESS`).
var grpcClientNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// grpcClientDefaults are applied to every declared named client. The keys are
// the client's fields; together they are every key RegisterGRPCClients knows.
var grpcClientDefaults = map[string]any{
	"enabled":                          true,
	"address":                          "",
	"timeout":                          "30s",
	"keep_alive.time":                  "10s",
	"keep_alive.timeout":               "1s",
	"keep_alive.permit_without_stream": true,
}

// grpcClientEnvFields maps env suffixes to client fields, longest suffix first
// so that `_KEEP_ALIVE_TIMEOUT` wins over `_TIMEOUT`.
var grpcClientEnvFields = func() []string {
	fields := make([]string, 0, len(grpcClientDefaults))
	for field := range grpcClientDefaults {
		fields = append(fields, field)
	}
	sort.Slice(fields, func(i, j int) bool {
		if len(fields[i]) != len(fields[j]) {
			return len(fields[i]) > len(fields[j])
		}
		return fields[i] < fields[j]
	})
	return fields
}()

// RegisterGRPCClients makes the named gRPC clients known to viper so that
// Unmarshal fills Scheme.GRPCClients from both the config file and the
// environment. Call it after the config file is read and before Unmarshal.
//
// Viper only resolves env vars for keys it already knows, and a map key such as
// a client name is not known in advance. So the client names are collected
// from the config file (`grpc_clients.<name>`) and from env vars of the form
// `GRPC_CLIENTS_<NAME>_<FIELD>` in environ (usually os.Environ()), and each
// name gets the per-client defaults. With viper.AutomaticEnv and a "." -> "_"
// key replacer, `GRPC_CLIENTS_<NAME>_<FIELD>` then overrides the file value.
//
// An env var with the GRPC_CLIENTS_ prefix but no known field suffix, or a
// client name that does not match ^[a-z][a-z0-9_]*$, is an error: it is
// almost always a typo that would otherwise silently leave a client unset.
func RegisterGRPCClients(environ []string) error {
	names := make(map[string]struct{})

	for name := range viper.GetStringMap(GRPCClientsKey) {
		names[name] = struct{}{}
	}

	for _, kv := range environ {
		key, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(key, grpcClientsEnvPrefix) {
			continue
		}
		name, ok := grpcClientNameFromEnv(strings.TrimPrefix(key, grpcClientsEnvPrefix))
		if !ok {
			return fmt.Errorf("env %s: unknown gRPC client setting (want %s<NAME>_<FIELD>, FIELD one of %s)",
				key, grpcClientsEnvPrefix, strings.Join(grpcClientEnvSuffixes(), ", "))
		}
		names[name] = struct{}{}
	}

	for name := range names {
		if !grpcClientNameRe.MatchString(name) {
			return fmt.Errorf("grpc client name %q: must match %s", name, grpcClientNameRe)
		}
		for field, value := range grpcClientDefaults {
			viper.SetDefault(GRPCClientsKey+"."+name+"."+field, value)
		}
	}

	return nil
}

// grpcClientNameFromEnv splits "<NAME>_<FIELD>" (prefix already removed) and
// returns the lowercased client name.
func grpcClientNameFromEnv(rest string) (string, bool) {
	upper := strings.ToUpper(rest)
	for _, field := range grpcClientEnvFields {
		suffix := "_" + envSuffix(field)
		if strings.HasSuffix(upper, suffix) && len(upper) > len(suffix) {
			return strings.ToLower(rest[:len(rest)-len(suffix)]), true
		}
	}
	return "", false
}

func envSuffix(field string) string {
	return strings.ToUpper(strings.ReplaceAll(field, ".", "_"))
}

func grpcClientEnvSuffixes() []string {
	out := make([]string, 0, len(grpcClientEnvFields))
	for _, field := range grpcClientEnvFields {
		out = append(out, envSuffix(field))
	}
	sort.Strings(out)
	return out
}

// EnabledGRPCClients returns the enabled gRPC clients by name, including the
// deprecated single `grpc_client` (as LegacyGRPCClientName) when it is enabled
// and no named client uses that name. It checks names and that every enabled
// client has an address. The returned configs are the ones in the scheme.
func (s *Scheme) EnabledGRPCClients() (map[string]*GRPCClientConfig, error) {
	out := make(map[string]*GRPCClientConfig, len(s.GRPCClients)+1)

	for name, cfg := range s.GRPCClients {
		if cfg == nil || !cfg.Enabled {
			continue
		}
		if !grpcClientNameRe.MatchString(name) {
			return nil, fmt.Errorf("grpc client name %q: must match %s", name, grpcClientNameRe)
		}
		if cfg.Address == "" {
			return nil, fmt.Errorf("grpc client %q: address is required (%s.%s.address)", name, GRPCClientsKey, name)
		}
		out[name] = cfg
	}

	if legacy := s.GRPCClient; legacy != nil && legacy.Enabled {
		if _, taken := s.GRPCClients[LegacyGRPCClientName]; !taken {
			if legacy.Address == "" {
				return nil, fmt.Errorf("grpc_client: address is required")
			}
			out[LegacyGRPCClientName] = legacy
		}
	}

	return out, nil
}
