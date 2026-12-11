# gRPC Guide

This guide explains how to use the gRPC module in the microservice template.

## Overview
- The gRPC module is optional and enabled via `grpc.enabled`.
- Module path: `internal/grpc/` (module pattern: Init → Start → Stop → HealthCheck).
- Health: standard `grpc.health.v1` service is registered.
- Middleware: logging + recovery (no Sentry).
- Protocol sources: the bundled example API in `api/proto/` and, optionally, a shared protocols repository added under `protocols/` via git subtree (see below).

## Configuration

```yaml
grpc:
  enabled: true
  host: 0.0.0.0
  port: 9090
  timeout: 30s
  max_send_msg_size: 62914560   # 60MB
  max_recv_msg_size: 62914560   # 60MB
  num_stream_workers: 0         # 0 uses default
```

Env vars map with uppercase and underscores (e.g., `GRPC_ENABLED`, `GRPC_PORT`).

## Protobuf Workflow

Protobuf code is generated with [Buf](https://buf.build) using the locally installed, version-pinned
`protoc-gen-go` and `protoc-gen-go-grpc` plugins (no `protoc`, no Buf registry access). Generated
`*.pb.go` files are not committed; `make generate` (or `make generate-proto`) produces them.

There are two proto sources:

| Directory | What | Generated import path |
|-----------|------|-----------------------|
| `api/proto/` | Bundled example API (`userservice`) used by `internal/grpc`, `internal/grpcclient` and `pkg/userservice` | `<module>/api/proto/userservice` (explicit `go_package`) |
| `protocols/` | Shared protocols repository added as a git subtree (absent in a fresh template) | `<module>/protocols/<path>` (rewritten by `buf.gen.yaml`) |

The example lives in `api/proto/` (not `protocols/`) so that `make proto-setup` can add a shared
protocols repository at `protocols/` on a fresh template without conflicts, and the example keeps
building next to it until you remove it.

### Shared protocols (git subtree)

```bash
# Requires a clean working tree (git subtree requirement); PROTO_REPO/PROTO_BRANCH are optional
make proto-setup PROTO_REPO=https://github.com/your-org/your-protocols.git PROTO_BRANCH=main
make generate                        # generates api/proto and protocols/
make proto-update                    # later: pull upstream changes into protocols/
```

The `go_package` options written in the shared `.proto` files point at the protocols repository
itself. `buf.gen.yaml` enables Buf managed mode with a `go_package_prefix` override of
`<module>/protocols`, so a file `protocols/user/v1/user.proto` is generated to
`protocols/user/v1/*.pb.go` and imported as `<module>/protocols/user/v1`. `make rename` updates the
prefix together with the module path.

### Targets
```bash
make generate-proto                   # Generate api/proto and (if present) protocols/
make proto-generate PROTO_PACKAGE=user # Generate one package of protocols/
make buf-lint                         # Lint api/proto and protocols/
make buf-breaking                     # Breaking-change check for protocols/ against main
make proto-clean                      # Remove generated *.pb.go
```
`make proto-generate-all` and `make buf-generate-all` are kept as aliases of `make generate-proto`.

## Handler Implementation Pattern

Handlers for specific services should live under `internal/grpc/` and register via `registerHandlers()`. Pull generated protos from the shared protocols repo first, then add conversions and handlers for your services.

### Example pattern
- Validate inputs, call service methods, and convert models to proto.
- Use `google.golang.org/grpc/status` and `codes` for errors.

## Proto Conversion Helpers

Add conversion helpers for your services under `internal/grpc/` (e.g., `conversions.go` per service). These should map between internal models and generated proto types.

## Health Checks

- Standard gRPC health service (`grpc.health.v1.Health`) registered in `Server.RegisterHealthService()`.
- Use `grpcurl -plaintext localhost:9090 grpc.health.v1.Health/Check` to probe.

## Running and Testing

1) Enable gRPC:
```bash
export GRPC_ENABLED=true
export GRPC_PORT=9090
```

2) Run the app:
```bash
make run
```

3) Unit + integration tests (gRPC package only):
```bash
make test-grpc
```

4) Test with grpcurl:
```bash
grpcurl -plaintext localhost:9090 list
grpcurl -plaintext localhost:9090 grpc.health.v1.Health/Check
```

## Adding New gRPC Services

1. Pull/update protocols from the shared repo (`make proto-setup` / `make proto-update`).
2. Generate code (Buf preferred): `make buf-generate PROTO_PACKAGE=<service>`.
3. Add conversion helpers in `internal/grpc/` for your types.
4. Implement handlers using `service.IService` (or other deps) and register them in `registerHandlers()`.

## Calling Other gRPC Services (named clients)

The server side above is independent of the client side. To call peers, configure one named client per peer and fetch a typed stub by name:

```bash
export GRPC_CLIENTS_WAITLIST_ADDRESS=waitlist:9090
export GRPC_CLIENTS_ORACLE_ADDRESS=oracle:9090
```

```go
waitlist, err := grpcclient.Client(app.GRPCClients(), "waitlist", waitlistv1.NewWaitlistServiceClient)
```

Each client is its own module (`grpc-client:<name>`) with its own health check. Clients can use TLS / mTLS (`grpc_clients.<name>.tls.*`, see [TLS and mTLS](#tls-and-mtls)). See the gRPC Client Module Pattern in [MODULE_DEVELOPMENT.md](./MODULE_DEVELOPMENT.md#grpc-client-module-pattern) and the README for all options.

## TLS and mTLS

TLS is optional for the server and for every client; plaintext stays the default for local development.
The same `tls` block is used by the server (`grpc.tls`), every named client (`grpc_clients.<name>.tls`) and
the deprecated single client (`grpc_client.tls`, which becomes the `users` named client):

| Key | Default | Applies to | Meaning |
|-----|---------|------------|---------|
| `tls.enabled` | `false` | all | Turn TLS on |
| `tls.cert_file` | `""` | all | PEM certificate chain (required for the server; client certificate for mTLS) |
| `tls.key_file` | `""` | all | PEM private key (set together with `cert_file`) |
| `tls.ca_file` | `""` | all | CA bundle to verify the peer. Server: verifies client certs. Client: verifies the server (system roots when empty) |
| `tls.require_client_cert` | `true` | server only | Require and verify client certificates (mTLS); needs `ca_file`. When false, a client cert is verified only if sent and `ca_file` is set |
| `tls.server_name` | `""` | clients only | Expected server name (defaults to the host of `address`) |
| `tls.reload_interval` | `30s` | all | How often files are re-checked on handshake (`0s` = every handshake) |

```yaml
grpc:
  enabled: true
  tls:
    enabled: true
    cert_file: /etc/tls/tls.crt   # cert-manager secret mount
    key_file: /etc/tls/tls.key
    ca_file: /etc/tls/ca.crt
    require_client_cert: true

grpc_clients:
  billing:
    address: billing:9090
    tls:
      enabled: true
      cert_file: /etc/tls/tls.crt
      key_file: /etc/tls/tls.key
      ca_file: /etc/tls/ca.crt
```

Env: `GRPC_TLS_ENABLED`, `GRPC_TLS_CERT_FILE`, ..., `GRPC_CLIENTS_<NAME>_TLS_ENABLED`,
`GRPC_CLIENTS_<NAME>_TLS_CA_FILE`, `GRPC_CLIENTS_<NAME>_TLS_SERVER_NAME`, ..., `GRPC_CLIENT_TLS_*` (legacy).

Behavior:
- Minimum TLS 1.2; TLS 1.3 is negotiated whenever both sides support it.
- Unknown keys are startup errors: a typo under `grpc.tls`, `grpc_client.tls` or `grpc_clients.<name>.tls`
  (file or env), `server_name` on the server and `require_client_cert` on a client. Client names must not end
  in `_tls` (ambiguous in env).
- Settings are validated at Init: TLS enabled with missing or unreadable files, a cert without its key, or
  `require_client_cert` without `ca_file` fails startup, before the port is bound / the client is used.
- Client TLS lives in the named client's dial options (`dialOptions` in `internal/grpcclient/module.go`,
  credentials in `credentials.go`), so every `grpc_clients.<name>` and the legacy `grpc_client` (as `users`)
  use it. `pkg/userservice.New` (not used by the app) dials plaintext unless you pass
  `grpc.WithTransportCredentials(...)` in its `opts`.
- **Certificate reload without restart.** `pkg/tlsreload` re-reads the certificate, key and CA bundle at most
  once per `reload_interval`, on handshake, and swaps them in when their content changed. This covers
  short-lived cert-manager certificates and Kubernetes secret mounts (updated by a symlink swap). The server
  uses `GetConfigForClient`, so each new handshake gets the current certificate and client CA pool. Clients
  build their TLS config per handshake (current client certificate and root CAs). Existing connections keep
  their certificate until they reconnect. The key pair and the CA bundle are reloaded independently; a broken
  intermediate state, such as a new cert with the old key, keeps the previous key pair and logs a warning.
- `pkg/tlsreload` and `internal/tlsconfig` do not depend on gRPC; reuse them for other transports
  (`Reloader.ServerConfig(clientAuth, "h2", "http/1.1")` for HTTPS, tracked in issue #53).

**Kubernetes probes with mTLS.** With `grpc.tls.enabled=true` the gRPC port only accepts TLS and, by default,
requires a client certificate, so the kubelet's built-in `grpc:` probe (always plaintext) fails and the pod
restarts. Probe the plaintext health port instead (`health.enabled=true`, `HEALTH_PORT`, default 8081;
template PR #52): liveness `httpGet /health`, readiness `httpGet /ready` on that port. It is not behind TLS
and is not exposed in the Service.

Probe a TLS server by hand:
```bash
grpcurl -cacert ca.crt -cert tls.crt -key tls.key localhost:9090 list
```

## Production Notes
- Keep health checks fast (<2s).
- Adjust keep-alives and message sizes via config if needed.
- Enable TLS/mTLS with `grpc.tls.*` and the clients' `tls.*` keys (see [TLS and mTLS](#tls-and-mtls)); plaintext is the default. With mTLS on, probe the plaintext health port, not the gRPC port.
- For metrics/tracing, add interceptors later (kept minimal here).
