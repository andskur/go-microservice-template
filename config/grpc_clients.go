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

// grpcClientReservedSuffixes are rejected at the end of a client name: they
// are the prefixes of nested client fields, so with them the env var of one
// client would also be the env var of another. `GRPC_CLIENTS_X_KEEP_ALIVE_TIMEOUT`
// is both client `x_keep_alive` field `timeout` and client `x` field
// `keep_alive.timeout`; `GRPC_CLIENTS_X_TLS_ENABLED` is both client `x_tls`
// field `enabled` and client `x` field `tls.enabled`.
var grpcClientReservedSuffixes = []string{"_keep_alive", "_tls"}

// validateGRPCClientName checks that name can be used in both the config file
// and env.
func validateGRPCClientName(name string) error {
	if !grpcClientNameRe.MatchString(name) {
		return fmt.Errorf("grpc client name %q: must match %s", name, grpcClientNameRe)
	}
	for _, suffix := range grpcClientReservedSuffixes {
		if strings.HasSuffix(name, suffix) {
			return fmt.Errorf("grpc client name %q: must not end in %q (ambiguous in env)", name, suffix)
		}
	}
	return nil
}

// grpcClientDefaults are applied to every declared named client. The keys are
// the client's fields; together they are every key RegisterGRPCClients knows.
var grpcClientDefaults = withTLSDefaults(map[string]any{
	"enabled":                          true,
	"address":                          "",
	"timeout":                          "30s",
	"keep_alive.time":                  "10s",
	"keep_alive.timeout":               "1s",
	"keep_alive.permit_without_stream": true,
}, "tls.", clientTLSDefaults)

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
// An unknown field, in the config file (`grpc_clients.<name>.<field>`) or in
// env (a GRPC_CLIENTS_ var without a known field suffix), is an error, and so
// is a client name that does not match ^[a-z][a-z0-9_]*$ or ends in
// "_keep_alive" or "_tls": these are almost always typos that would otherwise
// silently leave a setting at its default. Only grpc_clients (and, through
// ValidateTLSKeys, the grpc.tls and grpc_client.tls blocks) is checked this strictly.
func RegisterGRPCClients(environ []string) error {
	names := make(map[string]struct{})

	if err := checkGRPCClientFileKeys(names); err != nil {
		return err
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
		if err := validateGRPCClientName(name); err != nil {
			return err
		}
		for field, value := range grpcClientDefaults {
			viper.SetDefault(GRPCClientsKey+"."+name+"."+field, value)
		}
	}

	return nil
}

// checkGRPCClientFileKeys adds the client names declared in the config file to
// names and rejects keys under `grpc_clients.<name>` that are not client fields.
// Call it before the per-client defaults are set, so only file keys are seen.
func checkGRPCClientFileKeys(names map[string]struct{}) error {
	prefix := GRPCClientsKey + "."
	for _, key := range viper.AllKeys() {
		rest, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		name, field, _ := strings.Cut(rest, ".")
		if field == "" && viper.Get(key) == nil {
			// `grpc_clients: {<name>: }` declares a client with no settings;
			// keep it so it fails on the address check, not as a typo.
			names[name] = struct{}{}
			continue
		}
		if _, known := grpcClientDefaults[field]; !known {
			return fmt.Errorf("config %s: unknown gRPC client setting (fields: %s)",
				key, strings.Join(grpcClientFields(), ", "))
		}
		names[name] = struct{}{}
	}

	// A client given as an empty map (`<name>: {}`) has no keys in
	// viper.AllKeys(), so collect the declared names from the map as well.
	for name, value := range viper.GetStringMap(GRPCClientsKey) {
		if m, ok := value.(map[string]any); ok && len(m) == 0 {
			names[name] = struct{}{}
		}
	}
	return nil
}

func grpcClientFields() []string {
	fields := append([]string(nil), grpcClientEnvFields...)
	sort.Strings(fields)
	return fields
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
		if err := validateGRPCClientName(name); err != nil {
			return nil, err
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
