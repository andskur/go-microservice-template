# go-microservice-template

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](./LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go)](https://go.dev/)

A minimal Go microservice template with Cobra/Viper CLI wiring, ldflags-driven versioning, logrus logging, Makefile targets, tests, and GitHub Actions CI/CD (lint/test/build on PRs/main plus auto-tagged releases on `main`). The structure is intentionally simple so you can plug in your runtime workloads quickly.

## Quickstart
- Requirements: Go 1.26+, GNU `make`. Docker is optional (image build, `make lint-docker`).
- Clone and create your branch: `git checkout -b feature/your-branch`.
- Generate code: `make generate` (protobuf + swagger; generated code is not committed, see [Code generation](#code-generation)).
- Build: `make build` (binary `./microservice-template`).
- Run: `make run` (invokes `go run -race cmd/microservice-template.go serve`).
- Version: `./microservice-template --version`.
- Lint: `make lint` (pinned golangci-lint v2) or `make lint-docker` (same version in Docker).
- Vulnerabilities: `make vuln` (pinned govulncheck; reachable vulnerabilities only).
- Test: `make test` (race detector) or single test `go test ./... -run TestName -count=1`.
- Generate + test: `make test-with-gen` (runs proto + swagger generation first).
- Generate + lint: `make lint-with-gen` (runs proto + swagger generation first).
- gRPC tests: `make test-grpc` (runs gRPC package including integration).
- HTTP tests: `make test-http` (runs HTTP package tests).
- Coverage: `make test-coverage` (writes `coverage.out`).
- Tidy deps: `make tidy`; update deps: `make update`.
- HTTP quickstart: see [docs/HTTP_SWAGGER_GUIDE.md](./docs/HTTP_SWAGGER_GUIDE.md); enable with `HTTP_ENABLED=true`, generate API with `make generate-api`, test with curl.
- gRPC quickstart: see [docs/GRPC_GUIDE.md](./docs/GRPC_GUIDE.md); enable with `GRPC_ENABLED=true`, test with grpcurl; use shared protocols from `https://github.com/andskur/protocols-template.git`.

### Renaming the project
- Command: `make rename NEW_NAME=my-service` or `make rename NEW_NAME=github.com/your-org/my-service` (required parameter).
- NEW_NAME is a Go module path (domains with dots and mixed-case path elements are fine); its last element becomes the binary name and must be lowercase letters, digits and hyphens.
- Updates: module path and imports, Makefile vars, entrypoint file, Cobra root `Use`, Dockerfile (`COPY` and `ENTRYPOINT`), `.gitignore`/`.dockerignore` binary entries, dev database name (`<name>_dev` in docker-compose, Makefile, config defaults), example proto `go_package`, buf `go_package_prefix`, docs, optional git remote (`NEW_REMOTE=...`).
- Generated code is never edited in place: rename deletes it and runs `make generate`, so the swagger API type always matches go-swagger's own naming (e.g. `ip-ratelimit` → `IPRatelimitAPIAPI`). Running `make generate` before or after `make rename` makes no difference.
- Verify after rename: `go build ./... && go test -race ./...`, `docker build .`, `./<new-binary> --version`.

## Features
- Simple, small footprint using standard libs plus Cobra/Viper/logrus.
- **Module system** for optional components (repository, service, HTTP, gRPC, queue, etc.).
- **HTTP REST API** with Swagger/OpenAPI spec-first approach using go-swagger.
- **gRPC API** with protocol buffer code generation and health checks.
- Version metadata injected via ldflags (`pkg/version`).
- Structured logging via `pkg/logger` singleton.
- Makefile targets for build/run/lint/test/tidy/update/generate-api.
- CI pipeline: lint/test/build on PRs and `main`; release pipeline auto-tags `vX.Y.Z` on `main`, publishes a GitHub release and, when a registry is configured, pushes the image under the same tag.
- Tests included for CLI wiring, config defaults, versioning, logger singleton, helpers, HTTP and gRPC modules.
- Rename-friendly: single placeholder name with automated `make rename` target.

## Project Structure
```
go-microservice-template/
├── api/                        # Swagger/OpenAPI spec + example protobuf API (api/proto)
├── cmd/                        # CLI entry + commands
├── config/                     # Viper defaults and scheme
├── db/migrations/              # Database migration files (golang-migrate)
├── docs/                       # Additional guides (HTTP_SWAGGER_GUIDE, GRPC_GUIDE)
├── internal/
│   ├── application.go          # App wiring + module registration
│   ├── grpc/                   # gRPC module (server, interceptors)
│   ├── health/                 # Plaintext health port (Kubernetes probes)
│   ├── http/                   # HTTP module (handlers, middleware, auth)
│   ├── module/                 # Module interface/manager
│   ├── redis/                  # Redis client module (optional)
│   ├── nats/                   # NATS JetStream module (optional)
│   ├── repository/             # Repository module (optional)
│   ├── service/                # Business logic module
│   └── models/                 # Domain models/enums
├── pkg/                        # Reusable packages (logger, version)
├── protocols/                  # (optional) shared protocols added via `make proto-setup` (git subtree)
├── scripts/                    # Automation scripts (rename, swagger sync, template sync)
├── buf.gen.yaml                # Codegen for ./protocols (go_package prefix override)
├── .github/workflows/          # CI/CD pipelines
├── Dockerfile                  # Multi-stage container build
├── docker-compose.yml          # Local stack (Postgres/app)
├── Makefile                    # Build/run/lint/test/proto/swagger targets
├── README.md, AGENTS.md        # Docs and guidelines
└── go.mod, go.sum              # Dependencies
```

## Module System


This template uses a **module-based architecture** for optional components. Modules provide a standard lifecycle (Init → Start → Stop) and can be enabled/disabled via configuration.

### Available Module Slots

The template includes configuration placeholders for common modules:

| Module | Purpose | Config Key | Status |
|--------|---------|-----------|--------|
| Repository | Database-backed persistence (wraps DB connection) | `database` | ✅ Implemented (enabled when `database.enabled` is true) |
| Service | Business logic orchestrator (optional deps) | n/a | ✅ Implemented (always registered; repository optional) |
| HTTP | HTTP REST API server with Swagger/OpenAPI | `http` | ✅ Implemented (enabled when `http.enabled` is true) |
| gRPC Server | gRPC API server | `grpc` | ✅ Implemented (enabled when `grpc.enabled` is true) |
| gRPC Clients | Named clients for calling peer services, one module per client | `grpc_clients.<name>` | ✅ Implemented (none by default; a client is on once its address is set) |
| WebSocket | WebSocket server with pub/sub and rooms | `websocket` | ✅ Implemented (enabled when `websocket.enabled` is true) |
| Redis | Redis client (go-redis v9) injected into service and HTTP | `redis` | ✅ Implemented (enabled when `redis.enabled` is true) |
| NATS JetStream | Jobs and events: streams, retrying publisher, durable pull-consumer workers | `nats` | ✅ Implemented (enabled when `nats.enabled` is true) |
| Health port | Plaintext liveness/readiness probes for Kubernetes | `health` | ✅ Implemented (enabled when `health.enabled` is true) |
| Tracing | OpenTelemetry tracing (OTLP exporter) for HTTP and gRPC | `tracing` | ✅ Implemented (enabled when `tracing.enabled` is true) |

### Enabling Modules

Configuration can come from env vars (recommended) or an optional config file. Precedence: flags > env vars > config file > defaults.

Config file lookup:
- `--config /path/to/file.yaml` (or `CONFIG_FILE=/path/to/file.yaml`): this file is read and must exist. Any format Viper supports (yaml, json, toml, ...).
- Otherwise `config.{yaml,yml,json,toml,...}` is searched in `.`, `./config` and `/etc/<binary-name>`; it is optional.
- Env vars always override values from the file (`http.rate_limit.burst` → `HTTP_RATE_LIMIT_BURST`).

**Env example (preferred):**
```bash
export DATABASE_ENABLED=true
export DATABASE_DRIVER=postgres
export DATABASE_HOST=localhost
export DATABASE_PORT=5432
```

**config.yaml example (optional):**
```yaml
database:
  enabled: true
  driver: postgres
  host: localhost
  port: 5432
  # ... other settings
```

- The repository module registers only when `database.enabled` (or `DATABASE_ENABLED`) is `true`.
- The service module always registers; if no repository is available, database operations return clear errors.

See `config/scheme.go` for configuration structure definitions.

### Database Setup

The repository module requires PostgreSQL when enabled. It uses [Bun](https://bun.uptrace.dev)
(`github.com/uptrace/bun`) with Bun's native `pgdriver` and `pgdialect`; pool settings
(`max_open_conns`, `max_idle_conns`, `conn_max_lifetime`) are applied to the underlying `database/sql` pool.

| Key | Env | Default | Notes |
|-----|-----|---------|-------|
| `database.ssl_mode` | `DATABASE_SSL_MODE` | `disable` | `disable`, `require` (encrypt, no verification), `verify-ca`, `verify-full` |
| `database.ssl_root_cert` | `DATABASE_SSL_ROOT_CERT` | empty | PEM CA bundle for `verify-ca`/`verify-full` (a managed Postgres CA such as the RDS bundle); empty = system roots; rejected with `disable`/`require` |
| `database.dial_timeout` | `DATABASE_DIAL_TIMEOUT` | `5s` | TCP connect timeout (pgdriver) |
| `database.read_timeout` | `DATABASE_READ_TIMEOUT` | `10s` | per socket read; bounds each query until `IRepository` takes a `context.Context` (#54) |
| `database.write_timeout` | `DATABASE_WRITE_TIMEOUT` | `5s` | per socket write |
| `database.migrate_timeout` | `DATABASE_MIGRATE_TIMEOUT` | `15m` | replaces `read_timeout`/`write_timeout` in the `migrate` subcommand, so a slow migration is not cut off; keep it below the deploy Job deadline |

The `migrate` subcommand uses the same keys, except that `migrate_timeout` replaces the read and write timeouts. Repository logs and errors carry the user UUID only, never the email.

**Quick start with Docker:**
```bash
docker run --name postgres-dev \
  -e POSTGRES_USER=dev \
  -e POSTGRES_PASSWORD=dev \
  -e POSTGRES_DB=microservice_template_dev \
  -p 5432:5432 \
  -d pgvector/pgvector:0.8.1-pg16
```

Any PostgreSQL 13+ works. No default migration uses pgvector; the pgvector image only lets you try
the opt-in example in [`docs/examples/pgvector`](docs/examples/pgvector/README.md).

**Migrations are embedded in the binary** (`db/migrations/embed.go`) and applied with the `migrate`
subcommand, which reads the same `database.*` config (`DATABASE_*` env vars, config file, `ssl_mode` TLS)
as the repository module. It works in the scratch image, so a deployment can run it as a pre-deploy Job
(e.g. an Argo CD PreSync hook running `<image> migrate up`):
```bash
<binary> migrate up          # apply all pending migrations
<binary> migrate down N      # roll back the last N migrations
<binary> migrate version     # print the current version
<binary> migrate force V     # set the version after fixing a dirty state
```

**Available migration targets** (`DATABASE_HOST`, `DATABASE_USER`, ... override the local defaults):
```bash
make migrate-up           # Apply all pending migrations (go run . migrate up)
make migrate-down         # Roll back the last migration (N=2 for more)
make migrate-version      # Show current migration version
make migrate-force        # Force migration version (requires VERSION=)
make migrate-create       # Create new migration files (requires NAME=; uses the golang-migrate CLI)
make migrate-drop         # Drop all tables (⚠️ DANGER - requires confirmation; golang-migrate CLI)
make migrate-install      # Install the golang-migrate CLI (needed by migrate-create/migrate-drop only)
```

**Local development with Docker Compose:**
```bash
# Start Postgres and run `migrate up` from the service image before the app starts
make compose-up

# Stop services
make compose-down

# Restart services
make compose-restart
```

For production deployments, run `<image> migrate up` as a separate Job before the new version starts.

**Migration numbering:** `000001`-`000003` are the template's example schema; `000002` and `000003` are the
users example, so a service that replaces the users table replaces both. After the first template sync the
service owns the numbering in `db/migrations`; the template keeps optional examples (like pgvector) out of the
sequence. `000003` (users timestamps to `timestamptz`) is a template exception: it rewrites the table under an
`ACCESS EXCLUSIVE` lock and reads the old `timestamp` values as UTC, which only holds if the server `TimeZone`
was UTC. A real service with data uses expand/contract instead (add a column, backfill, switch, drop the old
column later). Details: [`db/migrations/README.md`](db/migrations/README.md).

**Integration tests** run only when `TEST_DATABASE_URL` is set; CI starts a Postgres service, runs the
migrations up, `down -all` and up (the last with `<binary> migrate up`) as a non-superuser that owns its
database, and sets it for `make test`. The repository tests need a migrated
database; the migration test (`internal/dbmigrate`) creates and drops its own scratch database, so the
login needs `CREATEDB` (the compose `dev` user has it):
```bash
make compose-up   # or any migrated Postgres
TEST_DATABASE_URL="postgres://dev:dev@localhost:5432/microservice_template_dev?sslmode=disable" \
  go test -race -run Integration ./internal/repository ./internal/dbmigrate
```

### HTTP REST API Setup

The HTTP module provides a REST API with Swagger/OpenAPI specification support using go-swagger.

**Generate API server code from spec** (go-swagger is installed automatically at the pinned version):
```bash
# Validate the swagger spec
make swagger-validate

# Generate server code from api/swagger.yaml
make generate-api
```

**Enable HTTP module:**
```bash
export HTTP_ENABLED=true
export HTTP_HOST=0.0.0.0
export HTTP_PORT=8080
export HTTP_MOCK_AUTH=true  # For local development (bypasses JWT validation)

# Run the service
make run
```

**Test the HTTP endpoints:**
```bash
# Health check (public endpoint; /health is an alias of /api/v1/health).
# Returns 503 when any registered module's HealthCheck fails.
curl http://localhost:8080/health

# Get user by email (requires auth in production, mock mode for dev)
curl -H "Authorization: Bearer test-token" \
  "http://localhost:8080/users?email=test@example.com"
```

**Available HTTP targets:**
```bash
make swagger-validate     # Validate swagger spec
make generate-api         # Generate server code from api/swagger.yaml
make swagger-clean        # Remove generated code
make test-http           # Run HTTP module tests
```

**Configuration options:**
- `http.enabled` - Enable/disable HTTP server (default: false)
- `http.host` - Server host (default: 0.0.0.0)
- `http.port` - Server port (default: 8080)
- `http.mock_auth` - Use mock authentication for development (default: false)
- `http.cors.enabled` - Enable CORS (default: true)
- `http.rate_limit.enabled` - Enable rate limiting (default: false)
- `http.rate_limit.requests_per_sec` / `http.rate_limit.burst` - Default limit per key, shared by routes without their
  own limit (default: 100.0 / 20)
- `http.rate_limit.routes.<name>.{rate,period,burst,match}` - Per-route limit: `rate` requests per `period` (default
  `1s`), up to `burst` at once (default `rate`). The route matches by `match` (`"POST /signups"`, method + swagger path
  template) or, without `match`, by the swagger `operationId` equal to `<name>`. Env vars only bind for registered
  routes: list your operationIds in `config.RateLimitRoutes()` (e.g. `HTTP_RATE_LIMIT_ROUTES_CREATESIGNUP_RATE=5`).
- `http.rate_limit.session.header` / `http.rate_limit.session.cookie` - Optional session id source (e.g.
  `X-Session-Id`, `cc_sid`). When present, the request is limited per session as well as per IP.
- `http.rate_limit.client_ip_header` - Client IP header set by the CDN/proxy (default: empty = off; e.g.
  `Ali-Cdn-Real-Ip` behind Alibaba Cloud CDN), read only when the TCP peer is in `http.rate_limit.trusted_proxies`
  (default: none, so the TCP peer IP is used). Set it only when that proxy overwrites the header: most proxies pass
  unknown client headers through, and clients could then pick their own IP
- `http.rate_limit.trust_forwarded_for` - Opt-in: also read `X-Forwarded-For` from trusted proxies (right-most hop
  that is not a trusted proxy) when the client IP header is absent (default: false)
- `http.rate_limit.idle_ttl` - Evict limiters of clients idle this long once their bucket has refilled (default: 5m;
  memory backend only; a route with a longer period keeps its limit)
- `http.rate_limit.backend` - `memory` (per replica, default) or `redis` (limits shared across replicas; GCRA in one
  Lua script call; requires `redis.enabled=true`, otherwise startup fails)
- `http.rate_limit.redis.key_prefix` - Prefix of the Redis limiter keys (default: `rl:`)
- `http.rate_limit.fail_open` - When the Redis backend errors: `true` allows the request (default), `false` returns 503.
  The HTTP module health check never depends on Redis (the Redis module reports Redis health).
- 429 responses carry `Retry-After` (seconds); limited responses carry `X-RateLimit-Limit` / `X-RateLimit-Remaining`.
  `X-RateLimit-Limit` reports the burst (max requests at once), not the sustained rate.
- Keys: every request is limited per client IP (and per session id if any); authenticated requests are additionally
  limited per user ID, so a user cannot escape the limit by switching IPs. With `http.mock_auth=true` all requests
  share the mock user.
- Health endpoints (`/health`, `/api/v1/health`) are never rate limited.

**Migration note (breaking): `X-Forwarded-For` is now opt-in.** Earlier versions read `X-Forwarded-For` whenever
`http.rate_limit.trusted_proxies` was set. Now it is read only with `http.rate_limit.trust_forwarded_for: true`
(env `HTTP_RATE_LIMIT_TRUST_FORWARDED_FOR=true`). If you set `trusted_proxies` and relied on `X-Forwarded-For`, enable
it (or configure `http.rate_limit.client_ip_header`). `trusted_proxies` with neither of them now fails at startup,
instead of putting all clients behind the proxy in one bucket.

For detailed HTTP development guide including adding new endpoints, authentication, and middleware, see [docs/HTTP_SWAGGER_GUIDE.md](./docs/HTTP_SWAGGER_GUIDE.md).

### gRPC Client Setup

The gRPC client module lets a service call any number of peer gRPC services, each through a **named client** (for example a gateway calling `waitlist`, `oracle` and `notifications`). HTTP handlers or services get a typed client by name, making this template a good fit for gateway/BFF (Backend for Frontend) patterns.

**Architecture Overview:**
- **One module per client**: every client under `grpc_clients.<name>` is its own module `grpc-client:<name>` (one connection, its own Init/Stop and health check in the module manager and in `/health`).
- **Typed lookup by name**: `grpcclient.Client(app.GRPCClients(), "waitlist", waitlistv1.NewWaitlistServiceClient)` returns a `waitlistv1.WaitlistServiceClient` on that client's connection, or `grpcclient.ErrClientNotConfigured`.
- **Example domain client**: `grpcclient.UserClient` wraps the pure client in `pkg/userservice/` (proto types only) and converts to `internal/models`; the HTTP example uses the client named `users`.
- **Service independence**: Service layer remains focused on local business logic only

**Enable clients** (off by default; declaring an address switches a client on):
```bash
export GRPC_CLIENTS_WAITLIST_ADDRESS="waitlist:9090"
export GRPC_CLIENTS_ORACLE_ADDRESS="oracle:9090"
export GRPC_CLIENTS_ORACLE_TIMEOUT="10s"

# Run the service
make run
```

Or in a config file:
```yaml
grpc_clients:
  waitlist:
    address: waitlist:9090
  oracle:
    address: oracle:9090
    timeout: 10s
```

**Configuration options** (per client; env `GRPC_CLIENTS_<NAME>_<FIELD>`, e.g. `GRPC_CLIENTS_ORACLE_KEEP_ALIVE_TIME`):
- `grpc_clients.<name>.address` - Peer address (required)
- `grpc_clients.<name>.enabled` - Switch a declared client off with `false` (default: true)
- `grpc_clients.<name>.timeout` - Upper limit for each unary call; an earlier caller deadline is kept (default: "30s"; "0s" = none)
- `grpc_clients.<name>.keep_alive.time` - Keep-alive ping interval (default: "10s")
- `grpc_clients.<name>.keep_alive.timeout` - Keep-alive timeout (default: "1s")
- `grpc_clients.<name>.keep_alive.permit_without_stream` - Send pings without streams (default: true)

Client names are lowercase letters, digits and `_`, starting with a letter (`^[a-z][a-z0-9_]*$`) and not ending in `_keep_alive` or `_tls`, so they map to env names unambiguously. An unknown field stops startup with an error, both in env (e.g. a typo like `GRPC_CLIENTS_WAITLIST_ADDR`) and in the config file (e.g. `grpc_clients.waitlist.timout`, or `grpc_clients.waitlist.tls.bogus` / `GRPC_CLIENTS_WAITLIST_TLS_BOGUS`). Connections are plaintext unless `tls.enabled` is set (see TLS / mTLS below). The health check reports a client as unhealthy only when it is not initialized or shut down, not while the peer is unreachable, so one peer being down does not take this service out of rotation; calls fail with `Unavailable` instead.

**Using a client:**
```go
// internal/application.go, after the client modules are initialized
waitlist, err := grpcclient.Client(app.grpcClients, "waitlist", waitlistv1.NewWaitlistServiceClient)
if err != nil {
    return fmt.Errorf("waitlist client: %w", err) // or treat as optional
}
httpModule := httpmod.NewModule(app.config.HTTP, app.svc, waitlist)
```

**Migrating from `grpc_client`:** the single `grpc_client.*` block (`GRPC_CLIENT_ENABLED`, `GRPC_CLIENT_ADDRESS`, ...) still works but is deprecated: when enabled it is registered as the named client `users` (unless `grpc_clients.users` is also set, which wins) and a warning is logged. Replace `GRPC_CLIENT_ENABLED=true` + `GRPC_CLIENT_ADDRESS=x` with `GRPC_CLIENTS_USERS_ADDRESS=x` (and `GRPC_CLIENT_<FIELD>` with `GRPC_CLIENTS_USERS_<FIELD>`). In code, `grpcclient.NewModule(cfg)` is now `grpcclient.NewModule(name, cfg)`; `grpcclient.IClient` no longer has lifecycle methods (the `Module` has them) and is implemented by `grpcclient.UserClient`. The module name, which is also the health check key, changes from `grpc-client` to `grpc-client:users` (one `grpc-client:<name>` per client); update anything that matches on it, such as alerts or `/health` consumers.

**TLS / mTLS (server and clients):**

Plaintext is the default. The gRPC server (`grpc.tls`), the single client (`grpc_client.tls`) and each
named client (`grpc_clients.<name>.tls`) accept the same block:

- `tls.enabled` (default: false)
- `tls.cert_file`, `tls.key_file` - PEM certificate and key (required for the server; client certificate for mTLS)
- `tls.ca_file` - CA bundle to verify the peer (clients fall back to system roots when empty)
- `tls.require_client_cert` - server only (default: true); requires `ca_file`
- `tls.server_name` - clients only; expected server name (default: host of `address`)
- `tls.reload_interval` - how often files are re-checked on handshake (default: "30s")

```bash
export GRPC_TLS_ENABLED=true
export GRPC_TLS_CERT_FILE=/etc/tls/tls.crt GRPC_TLS_KEY_FILE=/etc/tls/tls.key GRPC_TLS_CA_FILE=/etc/tls/ca.crt
export GRPC_CLIENTS_BILLING_TLS_ENABLED=true GRPC_CLIENTS_BILLING_TLS_CA_FILE=/etc/tls/ca.crt
```

Certificates and the CA bundle are reloaded from disk when they change (cert-manager rotation, secret
symlink swaps), so new handshakes use them without a restart. TLS 1.2 is the minimum. Invalid settings
fail at startup, and so do unknown keys under `grpc_clients.<name>.tls`, `grpc.tls` and `grpc_client.tls` (file and env). See [docs/GRPC_GUIDE.md](./docs/GRPC_GUIDE.md#tls-and-mtls).

**Handler integration patterns:**

The template demonstrates fetching from external service only. Alternative patterns are documented in handler code:

```go
// Pattern 1: External only (current implementation)
user, err := h.grpcClient.GetUserByEmail(ctx, email)

// Pattern 2: Local database only (commented alternative)
// user, err := h.service.GetUserByEmail(ctx, email)

// Pattern 3: External with local fallback (commented alternative)
// user, err := h.grpcClient.GetUserByEmail(ctx, email)
// if err != nil {
//     user, err = h.service.GetUserByEmail(ctx, email)
// }

// Pattern 4: Aggregate from both sources (commented alternative)
// externalUser, _ := h.grpcClient.GetUserByEmail(ctx, email)
// localUser, _ := h.service.GetUserByEmail(ctx, email)
// user = mergeUsers(externalUser, localUser)
```

**Test endpoints:**
```bash
# Requires external user-service running on configured address
export HTTP_ENABLED=true
export HTTP_MOCK_AUTH=true
export GRPC_CLIENTS_USERS_ADDRESS="user-service:9090"

make run

# Test the endpoint
curl -H "Authorization: Bearer test-token" \
  "http://localhost:8080/users?email=test@example.com"
```

**Error handling:**
- Returns **503 Service Unavailable** when the `users` client is not configured
- Maps gRPC errors: `not found` → 404, `invalid input` → 400, `unavailable` → 503

For detailed gRPC development guide including adding new services and proto definitions, see [docs/GRPC_GUIDE.md](./docs/GRPC_GUIDE.md).

### WebSocket Server Setup

The WebSocket module provides real-time bidirectional communication with pub/sub support and room management using `gorilla/websocket`.

**Enable WebSocket module:**
```bash
export WEBSOCKET_ENABLED=true
export WEBSOCKET_HOST=0.0.0.0
export WEBSOCKET_PORT=8082

# Run the service
make run
```

**Configuration options:**
- `websocket.enabled` - Enable/disable WebSocket server (default: false)
- `websocket.host` - Server host (default: 0.0.0.0)
- `websocket.port` - Server port (default: 8082)
- `websocket.max_message_size` - Max message size in bytes (default: 512000)
- `websocket.limits.max_connections` - Global connection limit (default: 0 = unlimited)
- `websocket.limits.max_connections_per_room` - Per-room limit (default: 0 = unlimited)

**Connect and test with wscat:**
```bash
# Install wscat
npm install -g wscat

# Connect
wscat -c ws://localhost:8082/ws

# Subscribe to a room
> {"type":"subscribe","room":"notifications"}
< {"type":"subscribed","room":"notifications","data":{"room":"notifications","client_count":1}}

# Publish to a room
> {"type":"publish","room":"notifications","data":{"message":"hello"}}

# Broadcast to all clients
> {"type":"broadcast","data":{"announcement":"server restart"}}
```

**Message types:**
- `subscribe` - Join a room
- `unsubscribe` - Leave a room
- `publish` - Send message to a room (must be subscribed)
- `broadcast` - Send message to all connected clients
- `ping` - Keepalive ping (server responds with `pong`)

**Health endpoint:**
```bash
curl http://localhost:8082/health
# Returns: {"status":"healthy","clients":5,"rooms":2}
```

For detailed WebSocket development guide, see [docs/WEBSOCKET_GUIDE.md](./docs/WEBSOCKET_GUIDE.md).

### Redis Setup

The Redis module (`internal/redis/`, [go-redis v9](https://github.com/redis/go-redis)) is off by default. When enabled it
PINGs Redis during `Init` and closes the pool on `Stop`. If Redis is unreachable at startup, startup fails by default
(`redis.require_on_start=true`); set it to `false` for services that must start during a Redis outage (for example a
rate limiter that fails open), and go-redis reconnects once Redis is back. `HealthCheck` reflects only the module's own
state (fails before `Init` / after `Stop`), so a Redis outage does not turn `/health` 503 and take every pod out of
rotation; `Ping(ctx)` checks reachability for diagnostics. Caller context deadlines bound every command
(`ContextTimeoutEnabled`), so a stuck server cannot hold a request for the full read timeout. The client (`redis.UniversalClient`) is injected into the
service (`service.WithRedis`) and HTTP (`http.WithRedis`) modules; it is `nil` when Redis is disabled, so code using it
must check for `nil`.

```bash
make compose-up            # starts postgres + redis (redis:8.8.6-alpine on localhost:6379)
export REDIS_ENABLED=true
make run
```

| Key | Env | Default | Description |
|-----|-----|---------|-------------|
| `redis.enabled` | `REDIS_ENABLED` | `false` | Enable the module |
| `redis.address` | `REDIS_ADDRESS` | `localhost:6379` | `host:port` |
| `redis.username` | `REDIS_USERNAME` | `""` | ACL username (Redis 6+) |
| `redis.password` | `REDIS_PASSWORD` | `""` | Password (empty = no AUTH) |
| `redis.db` | `REDIS_DB` | `0` | Logical database |
| `redis.pool_size` | `REDIS_POOL_SIZE` | `0` | Max connections (0 = go-redis default, 10 per CPU) |
| `redis.min_idle_conns` | `REDIS_MIN_IDLE_CONNS` | `0` | Idle connections kept open |
| `redis.dial_timeout` | `REDIS_DIAL_TIMEOUT` | `5s` | Connect timeout |
| `redis.read_timeout` | `REDIS_READ_TIMEOUT` | `3s` | Socket read timeout |
| `redis.write_timeout` | `REDIS_WRITE_TIMEOUT` | `3s` | Socket write timeout |
| `redis.tls.enabled` | `REDIS_TLS_ENABLED` | `false` | Connect over TLS (TLS 1.2+, server certificate always verified) |
| `redis.tls.ca_file` | `REDIS_TLS_CA_FILE` | `""` | PEM CA bundle to verify the server (empty = system roots) |
| `redis.tls.server_name` | `REDIS_TLS_SERVER_NAME` | `""` | Name to verify (empty = host of `redis.address`) |
| `redis.require_on_start` | `REDIS_REQUIRE_ON_START` | `true` | Fail startup if Redis is unreachable at `Init` |

Single-node client only (no Sentinel/Cluster); there is no option to skip certificate verification, use `redis.tls.ca_file`
for private CAs.

### NATS JetStream Setup

Optional module for background jobs and events (`internal/nats`, off by default). Start a local server with
`docker compose up -d nats` (JetStream enabled, monitoring on `:8222`).

On `Init` it connects and creates or updates the streams and durable pull consumers listed in config. It provides
`Publish(ctx, subject, data, opts...)` (stream ack, retries with backoff, `Nats-Msg-Id` dedup) and
`RegisterHandler(stream, durable, handler)` for workers: `nil` → Ack, error → Nak with delay (consumer `backoff` or
`nak_delay`), `nats.Permanent(err)`/panic or `max_deliver` reached → Term. Trace context travels in message headers
via the global OTel propagator. `Stop` stops consuming and waits for in-flight handlers. Health reflects the module's
own state (fails before Init or once the connection is closed, not during a temporary reconnect); `Ping(ctx)` checks
server reachability. Set at most one auth method; prefer `creds_file`. URLs are logged with userinfo redacted.
`EnsureStream`/`EnsureConsumer` create streams and
consumers from a service's own config keys (e.g. env-prefixed names). Messages should carry ids only; the worker loads
the rest from the database.

| Key | Env | Default |
|-----|-----|---------|
| `nats.enabled` | `NATS_ENABLED` | `false` |
| `nats.url` (comma-separated) | `NATS_URL` | `nats://localhost:4222` |
| `nats.name` | `NATS_NAME` | `microservice-template` |
| `nats.user` / `nats.password` / `nats.token` / `nats.creds_file` (one method) | `NATS_USER` / `NATS_PASSWORD` / `NATS_TOKEN` / `NATS_CREDS_FILE` | empty |
| `nats.tls.ca_file` / `nats.tls.cert_file` / `nats.tls.key_file` | `NATS_TLS_CA_FILE` / `NATS_TLS_CERT_FILE` / `NATS_TLS_KEY_FILE` | empty (system CAs, no client cert) |
| `nats.connect_timeout` / `nats.reconnect_wait` | `NATS_CONNECT_TIMEOUT` / `NATS_RECONNECT_WAIT` | `5s` / `2s` |
| `nats.max_reconnects` | `NATS_MAX_RECONNECTS` | `-1` (forever) |
| `nats.publish_timeout` / `nats.publish_retries` / `nats.publish_retry_wait` | `NATS_PUBLISH_TIMEOUT` / `NATS_PUBLISH_RETRIES` / `NATS_PUBLISH_RETRY_WAIT` | `5s` / `3` / `200ms` |
| `nats.nak_delay` | `NATS_NAK_DELAY` | `5s` |
| `nats.streams[]`: `name`, `subjects`, `retention`, `max_age`, `storage`, `replicas`, `duplicates` | config file only | none |
| `nats.consumers[]`: `stream`, `durable`, `filter_subject`, `ack_wait`, `max_deliver`, `backoff`, `max_ack_pending`, `workers` | config file only | none |

Publishing after a DB commit is lost if the process dies between commit and publish; use a transactional outbox when
that matters. See [docs/NATS_GUIDE.md](./docs/NATS_GUIDE.md) for config examples, wiring and handler usage.

### Health Port (Kubernetes probes)

A small plaintext HTTP server just for the kubelet's liveness and readiness probes. It runs its own `http.Server`, separate from the HTTP API module, so probes keep working when gRPC and the HTTP API use mTLS (the kubelet can't present a client certificate). It serves nothing else: **don't put this port in the Kubernetes Service.**

**Enable it:**
```bash
export HEALTH_ENABLED=true
export HEALTH_PORT=8081       # default
make run

curl -i http://localhost:8081/health   # liveness
curl -i http://localhost:8081/ready    # readiness
```

| Endpoint | 200 when | 503 when |
|----------|----------|----------|
| `GET /health` (liveness) | the process runs, including the shutdown drain | never (it stops answering when the listener closes, last in shutdown) |
| `GET /ready` (readiness) | every module's `HealthCheck` passes | a module fails, or shutdown has begun |

Bodies are small JSON with no error details (those go to the log):
```json
{"modules":{"grpc":"ok","health":"ok","http":"ok","repository":"failing","service":"ok"},"status":"failing"}
```

Readiness reflects **this pod's own state**, never upstream health. The gRPC client module reports healthy unless it's shut down, so a peer being down doesn't take every caller out of rotation. A module whose outage shouldn't fail `/ready` either (e.g. Redis behind a fail-open rate limiter) can implement `ReadinessExempter` or be listed in `health.readiness_exempt`: its status still shows as `failing_exempt`, but `/ready` stays 200.

The health module is registered first, so it **starts first and stops last**. On shutdown `/ready` turns 503 before any other module stops; with `health.shutdown_delay` set, the app then waits that long (transports still serving) so the pod leaves the Service endpoints before its listeners close.

**Configuration options:**
- `health.enabled` / `HEALTH_ENABLED` - Enable the health port (default: false)
- `health.host` / `HEALTH_HOST` - Bind address (default: 0.0.0.0; the kubelet probes the pod IP)
- `health.port` / `HEALTH_PORT` - Port (default: 8081)
- `health.shutdown_delay` / `HEALTH_SHUTDOWN_DELAY` - Time `/ready` reports 503 before modules stop (default: 0s; e.g. `5s`; at most 30s). The modules then get their own 30s to stop, so set the pod's `terminationGracePeriodSeconds` above `shutdown_delay` + 30s.
- `health.readiness_exempt` / `HEALTH_READINESS_EXEMPT` - Module names whose failure doesn't fail `/ready` (default: none; env as a comma list: `redis,nats`)

Server timeouts are tight: 2s to read a request, 5s to write, and 1s for the module checks, which run concurrently. A check still running after 1s counts as failing (and an exempt one still doesn't fail `/ready`), so `/ready` answers in about 1s even when a module hangs. A probe `timeoutSeconds` of 2 is enough.

> The WebSocket module defaults to port 8082, so it doesn't clash with the health port.

**Kubernetes probe example:**
```yaml
ports:
  - name: health
    containerPort: 8081   # not listed in the Service
livenessProbe:
  httpGet: { path: /health, port: health }
  periodSeconds: 10
  timeoutSeconds: 2
  failureThreshold: 3
readinessProbe:
  httpGet: { path: /ready, port: health }
  periodSeconds: 5
  timeoutSeconds: 2
  failureThreshold: 2
```

See [docs/MODULE_DEVELOPMENT.md](./docs/MODULE_DEVELOPMENT.md#kubernetes-probes) for how module health checks feed the probes.

### Tracing (OpenTelemetry)

Optional, off by default. When enabled, the tracing module is registered right after the health module, **before all other modules**: it installs the global OpenTelemetry `TracerProvider` (OTLP exporter, `ParentBased(TraceIDRatioBased)` sampler) and the W3C TraceContext + Baggage propagator, and flushes pending spans on shutdown (bounded to 5s).

| Key | Env | Default | Description |
|---|---|---|---|
| `tracing.enabled` | `TRACING_ENABLED` | `false` | Enable tracing. |
| `tracing.endpoint` | `TRACING_ENDPOINT` | `localhost:4317` | OTLP collector `host:port` (use `4318` with `protocol=http`). |
| `tracing.protocol` | `TRACING_PROTOCOL` | `grpc` | OTLP transport: `grpc` or `http`. |
| `tracing.insecure` | `TRACING_INSECURE` | `true` | Plaintext to the collector (typical for a sidecar/in-cluster collector). Set `false` for TLS. |
| `tracing.sample_ratio` | `TRACING_SAMPLE_RATIO` | `1.0` | Fraction of new traces sampled (0..1); an incoming sampled parent is always honored. |
| `tracing.public_endpoint` | `TRACING_PUBLIC_ENDPOINT` | `false` | Internet-facing edge (e.g. a gateway): the HTTP server ignores incoming `traceparent` (new root span, remote parent kept as a link, so clients cannot force or suppress sampling) and drops incoming `baggage`. |
| - | `OTEL_EXPORTER_OTLP_TRACES_TIMEOUT` | `10000` | Exporter timeout in ms (standard OTel env var, read by the OTLP exporter). |

- Resource: `service.name` and `service.version` from `pkg/version`, `deployment.environment.name` from `env`; `OTEL_RESOURCE_ATTRIBUTES`/`OTEL_SERVICE_NAME` are merged too.
- Instrumented when enabled: HTTP server (`otelhttp`, span names like `GET /api/v1/users`, health endpoints excluded), gRPC server and every named gRPC client (`grpc_clients.<name>`; `otelgrpc` stats handlers, gRPC health checks excluded). When disabled, no instrumentation is installed at all.
- Logs: entries written with `logger.FromContext(ctx)` inside a span get `trace_id` and `span_id` fields.
- Privacy: spans carry ids and codes only. The HTTP server span never records the query string (`url.query`), the client IP (`client.address`, `network.peer.address`, incl. `X-Forwarded-For`/`Forwarded`) or `user_agent.original`: otelhttp only sees a scrubbed copy of the request, while handlers still get the original. gRPC span status descriptions carry the status code name only, never the status message (`tracing.ScrubStatusMessages`), on both client and server. Still, keep user input out of gRPC status messages and panic values out of logs (recovery logs the panic type and stack only).
- Sampling strategy: `ParentBased(TraceIDRatioBased(sample_ratio))` is head sampling, so it drops errors as readily as successes. Recommended: run services at `1.0` and do tail sampling in the collector (e.g. Grafana Alloy / OTel Collector `tail_sampling`: keep every error trace plus a percentage of the rest). Setting e.g. `0.2` in the service is simpler but loses about 80% of error traces before they reach the collector.
- Propagation is global (`otel.GetTextMapPropagator()`), so other transports (e.g. NATS message headers) inject/extract with the same propagator.

```bash
TRACING_ENABLED=true TRACING_ENDPOINT=otel-collector:4317 HTTP_ENABLED=true make run
```

### Adding Custom Modules

See [Module Development Guide](./docs/MODULE_DEVELOPMENT.md) for creating custom modules. The module system provides:

- **Standard lifecycle**: Init → Start → Stop with health checks
- **Dependency injection**: Modules depend on each other via constructor injection (explicit; no service locator)
- **Configuration-driven**: Enable/disable modules via YAML/env vars (repository depends on `database.enabled`; service always registers)
- **Graceful shutdown**: Automatic cleanup in reverse registration order

## Models & Enums
- Location: `internal/models` with Bun struct tags (`bun:"column"`) and hooks for database integration.
- Validation: implement `Validate() error` and return `*models.ValidationError` (`Field`, `Message`) for structured errors.
- Enums: typed ints with `String()` and case-insensitive `UserStatusFromString()`; add proto/JWT conversions later if needed.
- Hooks: `BeforeAppendModel` (Bun) generates UUIDv7 keys and timestamps on INSERT, refreshes `UpdatedAt` on UPDATE and stores enums as strings; `AfterScanRow` converts strings back to enums.
- Timestamps are `timestamptz` columns (migration `000003`); not-found reads return a wrapped `sql.ErrNoRows`.
- pgvector (opt-in, off by default): [`docs/examples/pgvector`](docs/examples/pgvector/README.md) has the migration, a `Document` model (`pgvector.Vector`) and a nearest-neighbor query to copy in; the template itself does not compile or depend on `pgvector-go`.

### Example: User Model
```go
// internal/models/user.go
user := &models.User{
    Email:  "test@example.com",
    Name:   "Jane Doe",
    Status: models.UserActive,
}

if err := user.Validate(); err != nil {
    if verr, ok := err.(*models.ValidationError); ok {
        // structured error with field context
        log.Printf("field=%s msg=%s", verr.Field, verr.Message)
    }
    return err
}
```

### Creating a New Model (pattern)
```go
// internal/models/widget.go
package models

type Widget struct {
    ID    uuid.UUID
    Name  string
    State WidgetState
}

func (w *Widget) Validate() error {
    if w.Name == "" {
        return newValidationError("name", "is required")
    }
    if w.State < WidgetActive || w.State >= widgetStateUnsupported {
        return newValidationError("state", "invalid value")
    }
    return nil
}
```

### Example: UserStatus Enum
```go
// internal/models/user_status.go
status := models.UserActive
fmt.Println(status.String()) // "active"

parsed, err := models.UserStatusFromString("DELETED")
if err != nil {
    // invalid value
}
fmt.Println(parsed == models.UserDeleted) // true
```

### Creating a New Enum (pattern)
```go
// internal/models/widget_state.go
package models

type WidgetState int

const (
    WidgetActive WidgetState = iota
    WidgetDisabled
    widgetStateUnsupported
)

var widgetStates = [...]string{
    WidgetActive:   "active",
    WidgetDisabled: "disabled",
}

func (s WidgetState) String() string {
    if s < 0 || int(s) >= len(widgetStates) {
        return ""
    }
    return widgetStates[s]
}

func WidgetStateFromString(v string) (WidgetState, error) {
    for i, r := range widgetStates {
        if strings.EqualFold(v, r) {
            return WidgetState(i), nil
        }
    }
    return widgetStateUnsupported, fmt.Errorf("invalid widget state %q", v)
}
```

## Limitations
This is a basic, generic Go microservice template designed to provide a clear structure and foundational tooling. It remains intentionally minimal.

## Configuration
- Defaults: `env` defaults to `prod` (`config/init.go:setDefaults`).
- Precedence: flags > env vars > config file.
- Env var naming: dots become underscores (Viper replacer).
- To add a config field:
  ```go
  // config/scheme.go
  type Scheme struct {
      Env  string // existing
      Port int    // new
  }

  // config/init.go
  func setDefaults() {
      viper.SetDefault("env", "prod")
      viper.SetDefault("port", 8080)
  }

  // cmd/root (bind a flag)
  cmd.Flags().Int("port", 0, "port to listen on")
  ```
  Precedence will ensure flag > env > config file for `port` as well.

## CLI
- Root command name: `microservice-template`.
- Subcommands: `serve` (current runtime hook). Add more via `cmd/<name>` and register on root.
- Version output: `./microservice-template --version` (ldflags populate `pkg/version`).
- `serve` lifecycle: `PreRun` logs version; `RunE` initializes and serves, and always stops the app on return (deferred). `serve` returns when a shutdown signal arrives (exit 0) or when a module's server fails at runtime (modules implementing `module.Failer`), in which case the process exits non-zero.
- Adding a new command (example):
  ```go
  // cmd/health/health.go
  package health

  import "github.com/spf13/cobra"

  func Cmd() *cobra.Command {
      return &cobra.Command{
          Use:   "health",
          Short: "Health probe",
          RunE: func(_ *cobra.Command, _ []string) error {
              // add checks here
              return nil
          },
      }
  }
  ```
  Register it in `cmd/microservice-template.go`: `rootCmd.AddCommand(health.Cmd())`.

## Development Workflow
- Format: `gofmt` (used via go tooling).
- Lint: `make lint` (golangci-lint v2, version pinned in the Makefile; see `.golangci.yml`). If the pinned golangci-lint cannot run with your local Go toolchain, use `make lint-docker`.
- Tests: `make test` (`go test -race ./...`); single test example `go test ./cmd/root -run TestInitializeConfig -count=1`.
- Build: `make build` (CGO disabled; ldflags inject version info).
- Deps: `make tidy` after changes; `make update` to bump modules.

## CI/CD
- Workflows: `.github/workflows/ci.yml` and `.github/workflows/release.yml`.
  - CI (`ci.yml`): on PRs and `main`, with Go 1.26 and actions pinned by commit SHA, runs `make generate`, a `go mod tidy` check, swagger/buf validation, `make lint`, `make test` (race), `make build` and `make vuln`; a second job builds the Docker image (not published) and smoke-tests `/health`.
  - Release (`release.yml`): on `main`, reruns generate/lint/test/build/vuln, computes the next semver tag `vX.Y.Z` from conventional commits (rules below; first release `v1.0.0`), pushes the tag and creates a GitHub release with autogenerated notes. It can then push the Docker image and bump a GitOps deploy repo; both are optional (see below). Without extra configuration it uses only `GITHUB_TOKEN` and the release is source-only.

### Version bump rules
`scripts/semver-bump.sh` reads the full messages of all commits since the last tag (`git log --format=%B`), not only the subjects. With squash merges the subject is the PR title (`SF-146: ...`), and GitHub lists the squashed commits in the body as `* feat(x): ...` lines. A conventional prefix counts at the start of any line, with or without a leading `* `:

- **major**: a line `type!:` or `type(scope)!:` with a lower-case type (e.g. `* feat(config)!: ...`), or a footer line that starts with `BREAKING CHANGE: ` / `BREAKING-CHANGE: ` (upper case). The words mid-line, e.g. in a sentence about the footer, do not count.
- **minor**: a line `feat:` / `feat(scope):` (`feature` and any case also count).
- **patch**: anything else, including a PR title alone.

Recommended repository setting (Settings → General → Pull Requests → Allow squash merging): default commit message **"Pull request title and commit details"** (API: `squash_merge_commit_title=PR_TITLE`, `squash_merge_commit_message=COMMIT_MESSAGES`). The subject is then always the `SF-xxx: ...` PR title, and the body lists the branch's commits as `* type: ...` lines, which decide the bump. If you edit the body when merging, keep at least one conventional line in it. `scripts/test-semver.sh` covers these cases with fixtures; the release job runs it before tagging, and you can run it locally with `bash scripts/test-semver.sh`.

### Releases and images
After the GitHub release, the `image` job builds the image from the `Dockerfile` (linux/amd64) at the release tag with `--build-arg VERSION=vX.Y.Z`, runs `<image> --version` and fails if it does not report `vX.Y.Z`, then pushes it as `<REGISTRY>/<REGISTRY_NAMESPACE>/<IMAGE_NAME>:vX.Y.Z`. The build runs `make build` inside the Dockerfile with the repository's `.git` in the context, so the binary gets the same version ldflags as a local build: tag `vX.Y.Z` (from `VERSION`), commit, branch `main`, origin URL and build date. `Release` is the tag too, so use that value as the Sentry release. The image carries the OCI labels `title`, `version`, `revision`, `created`, `source`, `url`, plus `description` and `licenses` when the GitHub repository has them.

Set these under Settings → Secrets and variables → Actions, on the repository or the organisation:

| Name | Kind | Required | Meaning |
| --- | --- | --- | --- |
| `REGISTRY` | variable | for image push | Registry host, e.g. an Alibaba ACR EE instance `myinstance-registry.eu-west-3.cr.aliyuncs.com`, `ghcr.io` |
| `REGISTRY_NAMESPACE` | variable | for image push | Namespace / organisation in the registry |
| `REGISTRY_USERNAME` | secret | for image push | Registry login |
| `REGISTRY_PASSWORD` | secret | for image push | Registry password or token |
| `IMAGE_NAME` | variable | no | Repository name in the registry; default: the GitHub repository name |
| `DEPLOY_REPO` | variable | for GitOps bump | `owner/repo` of the deploy repository |
| `DEPLOY_TOKEN` | secret | for GitOps bump | Token with contents write access to `DEPLOY_REPO` (fine-grained PAT or GitHub App token) |
| `DEPLOY_ENV` | variable | no | Environment folder; default `staging` |
| `DEPLOY_SERVICE` | variable | no | Service folder; default: `IMAGE_NAME` |
| `DEPLOY_VALUES_PATH` | variable | no | Full path of the values file; default `<DEPLOY_ENV>/<DEPLOY_SERVICE>/values.yaml` |
| `DEPLOY_BRANCH` | variable | no | Branch of the deploy repo; default: its default branch |

- If any of the four registry settings is missing, the `image` job skips the push with a notice in the run summary, and the release stays tag + GitHub release only. This is how the template's own repository runs.
- The `deploy` job runs only after a successful push. When no image was pushed it does not run at all (the `image` job's notice covers it). When the image was pushed but `DEPLOY_REPO` or `DEPLOY_TOKEN` is unset, it skips with its own notice. Otherwise it sets `image.tag` to `vX.Y.Z` in the values file (with `yq`), commits `chore(<service>): deploy vX.Y.Z to <env>` and pushes, refetching and retrying up to 3 times if the branch moved. A GitOps tool (e.g. Argo CD) watching that repo then rolls out the new tag.
- The values file must already exist and already have an `image.tag` key; the job fails rather than add one the chart would ignore. `yq -i` rewrites the whole file, so blank lines or quoting may change on the first bump: check it once against your deploy repo.
- Re-running an old release run re-pushes that image and sets that older tag in the deploy repo, i.e. it rolls staging back. "Re-run all jobs" on the latest run is safe: if the commit already carries a release tag, `prepare` reuses it instead of tagging the commit again.
- This job bumps staging only. Production is promoted by a PR in the deploy repo that copies the tag from staging, merged after checking staging; don't point `DEPLOY_ENV` at production.
- Branch protection (recommended): require the CI checks to pass before merging to `main` and limit direct pushes.

## Code generation
- Generated code (protobuf `*.pb.go`, `internal/http/server`, `internal/http/models`) is **not committed**. `make generate` is the single entry point and is used locally, in CI, by `make rename` and inside the Dockerfile, so `git clone && docker build .` works without any local tooling.
- All tools are pinned in the Makefile (`SWAGGER_VERSION`, `BUF_VERSION`, `PROTOC_GEN_GO_VERSION`, `PROTOC_GEN_GO_GRPC_VERSION`, `MIGRATE_VERSION`, `GOLANGCI_LINT_VERSION`, `GOVULNCHECK_VERSION`) and installed into `./bin` on first use (`make tools`). Changing a version reinstalls it.
- Protobuf is generated with `buf` and the local `protoc-gen-go`/`protoc-gen-go-grpc` plugins: no `protoc` and no network access to the Buf registry are needed.
- `api/proto/` holds the bundled example gRPC API (`userservice`). Shared protocols live in `protocols/` (see [docs/GRPC_GUIDE.md](./docs/GRPC_GUIDE.md)); `buf.gen.yaml` rewrites their `go_package` so they are imported as `<module>/protocols/<path>`.

## Docker
- `docker build .` builds from a clean checkout: the builder stage (golang 1.26, pinned by digest) installs the pinned tools, runs `make generate` and `make build`; the runtime image is `scratch` running as an unprivileged user.
- Example: `docker run -p 8080:8080 -e HTTP_ENABLED=true <image>` then `curl localhost:8080/health`.
- Version: the binary's version tag comes from `git describe` when `.git` is in the build context; override it with `docker build --build-arg VERSION=v1.2.3 .` (same as `make build TAG=v1.2.3`). The release workflow does this, so `docker run --rm <image> --version` reports the image tag.
- To use a config file in the container: mount it and pass `--config`, e.g. `docker run -v $PWD/config.yaml:/config.yaml <image> serve --config /config.yaml`.

## Versioning
- `Makefile` injects name/tag/commit/branch/remote/build date into `pkg/version` via ldflags.
- `pkg/version` formats a multi-line version string and handles unspecified values.
- Sample output:
  ```
  Template-service v0.0.0
  Branch main, commit hash: abcdef123
  Origin repository: https://github.com/org/repo
  Compiled at: 2026-01-16 20:58:09 +0000 UTC
  ©2026
  ```

## Logging
- `pkg/logger.Log()` returns a logrus logger with full timestamps.
- Example:
  ```go
  log := logger.Log()
  log.Infof("starting service", "env=%s", cfg.Env)
  log.Errorf("failed to start: %v", err)
  ```
- Configuration (applied right after config is loaded, before any module starts):

  | Key | Env | Default | Description |
  |---|---|---|---|
  | `log.format` | `LOG_FORMAT` | `text` | `text` (human-readable, stderr) or `json` (one object per line on stdout, for Loki and other shippers). |
  | `log.level` | `LOG_LEVEL` | `info` | `trace`, `debug`, `info`, `warn`, `error`. Unknown values fail startup with a clear error; `fatal` and `panic` are rejected because they would drop every error log. |

- JSON lines carry `time`, `level`, `msg`, plus `service` and `version` (from `pkg/version`). No personal data is added by default; the HTTP access log records the path only, never the query string.
- Redaction: `logger.RegisterRedactedKeys("email", "birth_date", ...)` masks the values of those field keys (case-insensitive) as `[REDACTED]` in every entry. It guards against a careless `WithField`; it does not inspect the message text, so never format personal data into messages.
- Request-scoped logging: `logger.FromContext(ctx)` returns an entry bound to `ctx`. Fields from extractors registered with `logger.RegisterContextExtractor` (e.g. `trace_id`/`span_id` from tracing) are added to entries that carry a context, in both formats. The gRPC logging interceptor and the HTTP logger middleware already use it.

## Extending the template
> **Note:** To rename an existing project, see the [Renaming the project](#renaming-the-project) section in Quickstart.

- Add config: update `Scheme`, `setDefaults`, and CLI flags; test binding like in `cmd/root/root_test.go`.
- Add commands: create `cmd/<name>` with `cobra.Command`, register on root in `cmd/microservice-template.go`.
  After renaming the entrypoint file (e.g., `cmd/yourservice.go`), register new commands there.
- Add runtime logic: implement `App.Init/Serve/Stop` with proper context/shutdown handling and graceful shutdown.
- Add tests: follow table-driven patterns; reset global state (Viper) in `t.Cleanup`.

## Keeping Up-to-Date with Template Changes

This project can receive updates from the upstream template: [go-microservice-template](https://github.com/andskur/go-microservice-template).

### Initial setup (downstream projects)
```bash
make template-setup
```
This will:
- Add the template remote (`template`)
- Fetch the latest template changes
- Create `.template-version` to track sync state

### Checking for updates
```bash
make template-status
make template-diff       # summary diff vs template/main
make template-diff v1.2.0 # diff against a specific tag
```

### Syncing updates
```bash
make template-fetch      # fetch latest template changes
make template-sync       # merge template/main into current branch
make template-sync v1.2.0 # merge a specific tag
```

After merging:
- Resolve any conflicts manually
- Run tests: `make test` (and `make build` if desired)
- Commit with a clear message (e.g., `chore: sync from template v1.2.0`)

### Files likely to need attention during sync
- `README.md`, `AGENTS.md` (project-specific docs)
- `internal/application.go` (module registration)
- `config/scheme.go` and `config/init.go` (config schema/defaults)
- `Makefile` (custom targets)

### Best practices
- Sync regularly to reduce conflicts
- Keep sync commits separate from feature work
- Review `make template-diff` before merging
- Use `.template-version` to record the last synced template ref (updated automatically on successful sync)

## Contributing
Contributions are welcome! Please feel free to submit a Pull Request.

For development guidelines and best practices, see [AGENTS.md](./AGENTS.md).

## License
This project is licensed under the MIT License — see the [LICENSE](./LICENSE) file for details.

## Author
Copyright (c) 2022 Andrey Skurlatov
