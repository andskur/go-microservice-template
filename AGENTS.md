# Agent Guide for go-microservice-template

Scope: applies to entire repo.
No other AGENTS.md or Cursor/Copilot rules found.

## Commands
- Prefer Makefile targets when available.
- Build: `make build` (uses ldflags for version info).
- Build binary output: `./microservice-template` in repo root.
- Run app: `make run` (invokes `go run -race cmd/microservice-template.go serve`).
- Show version template at runtime: `./microservice-template --version`.
- `cmd/microservice-template.go`: entry; wires cobra root + serve, executes CLI.
- Keep binary name driven by `APP` variable (`microservice-template`).
- Generate code: `make generate` (protobuf via buf + pinned local plugins, swagger via pinned go-swagger). Generated code is not committed.
- Rename project: `make rename NEW_NAME=my-service` or `NEW_NAME=github.com/org/my-service` (module path; last element = binary name, lowercase/digits/hyphens). Updates module/imports, Makefile, entrypoint, CLI `Use`, Dockerfile COPY+ENTRYPOINT, .gitignore/.dockerignore, dev DB name, example proto go_package, buf go_package_prefix, docs; optional NEW_REMOTE for git remote. It deletes and regenerates generated code itself (`make generate`), so order relative to `make generate` does not matter.
- After rename: verify with `go build ./... && go test -race ./...`, `docker build .`, `./<new-binary> --version`.
- For cross-compilation, override `GOOS`/`GOARCH` on make invocations.
- Optimize size with `-w -s`; avoid removing if debug symbols needed locally.
- Local stack helpers: `make compose-up`, `make compose-down`, `make compose-restart` (Postgres + migrations + Redis).

## Testing guidance
- Place tests alongside code (`*_test.go`).
- Use table-driven tests for branches.
- Avoid global state; reset viper changes in tests (use `t.Cleanup`).
- Prefer `require`/`assert`? Not present; stick to stdlib `testing`.
- For CLI commands, test `cobra.Command` behaviors with `ExecuteC`.
- For signal handling, use buffered channels and context where possible.
- Keep tests hermetic; avoid network/filesystem unless tempdir.
- Running single test example: `go test ./cmd/root -run TestInitializeConfig -count=1`.
- Use `make test-with-gen` if tests depend on generated proto/swagger; use `make lint-with-gen` when lint should include generated types.

## Linting & formatting
- Use `gofmt` on all Go files; do not hand-format.
- Golangci-lint v2 (version pinned in Makefile `GOLANGCI_LINT_VERSION`; `make lint` or `make lint-docker`). Config is checked in at `.golangci.yml` (v2 format) with extensive enables (errcheck, govet, staticcheck, revive, misspell, bodyclose, gosec, gocyclo, dupl, etc.).
- Custom settings: gocyclo min-complexity 15; dupl threshold 100; nakedret max 30 lines; line-length 120; errcheck checks type assertions.
- Test files exclude some linters (gocyclo, errcheck, dupl, gosec, goconst) per config.
- Keep lines < 120 chars when reasonable; no trailing whitespace; unix line endings.

## Imports
- Group imports: stdlib, blank line, third-party, blank line, local (`microservice-template/...`).
- Keep deterministic ordering (gofmt).
- Avoid import aliases unless necessary to disambiguate.
- Do not use dot imports.
- Prefer explicit package names over anonymous `_` except for tools.
- Remove unused imports promptly.

## Naming
- Exported identifiers need doc comments in Go style (`Name ...`).
- Keep acronyms in caps (`URL`, `ID`, `HTTP`).
- Functions should be verbs; types nouns.
- Avoid stutter with package names (e.g., `config.Scheme` not `config.ConfigScheme`).
- Avoid one-letter variables except tiny scopes (`i`, `j` in loops).
- Constants in PascalCase for exports, camelCase for internal.
- CLI command variables should be `cmd` or descriptive.

## Error handling
- Prefer `fmt.Errorf` with `%w` when wrapping.
- Return errors; avoid panics except truly unrecoverable.
- Log at the boundary; functions should return errors, not log + return.
- Use `pkg/logger.Log()` (logrus) with appropriate level; avoid noisy Info for errors.
- Include context in messages (`action: %w`).
- Config file: `--config <file>` / `CONFIG_FILE` (must exist) or optional `config.*` in `.`, `./config`, `/etc/<binary>`; env overrides file; see `cmd/root/root.go`.
- When stopping app, log underlying stop errors; do not swallow silently.

## Concurrency & lifecycle
- Use contexts for cancellation; propagate from CLI when adding long-running tasks.
- For goroutines, ensure shutdown via channels/context and `sync.WaitGroup`.
- Signal handling currently in `Serve`; avoid blocking forever without work.
- Use buffered channel size 1 for os.Signal as present.
- Close resources in `Stop`; make it idempotent.
- Avoid global mutable singletons; inject dependencies into `App`.

## Logging
- Use `pkg/logger.Log()` (logrus) accessor.
- Prefer structured messages with format verbs.
- Do not log secrets or PII.
- Keep startup logs concise; include version once.

## Configuration defaults
- Add new defaults in `config/init.go` with comments.
- Keep `Scheme` fields tagged and documented; align names with viper keys.
- Use concrete types; avoid `interface{}`.
- Validate config during `App.Init`; return errors not fatal exit.
- Document required settings in README and AGENTS when changing.

## Dependencies
- Keep `go.mod` tidy via `make tidy` after dependency changes.
- Avoid replacing module paths unless necessary; remove temporary replaces before commit.
- Vendor not used; rely on modules.
- For CLI dependencies, prefer minimal footprint; avoid heavy frameworks.
- Check licenses before adding new deps.

## Module System
- Modules are optional components implementing `module.Module` interface (Init/Start/Stop/HealthCheck).
- Located in `internal/module/` package; Manager handles lifecycle orchestration.
- Lifecycle: Init → Start → Stop (Stop happens in reverse order for LIFO cleanup).
- Registration order determines initialization order; manual wiring in `internal/application.go`.
- Each module may have config in `config/scheme.go` with defaults in `config/init.go`; some modules (e.g., service) are always on and rely on optional dependencies instead of a config flag.
- Module dependencies: use constructor injection (type-safe, explicit); allow nil for optional deps and handle gracefully.
- Keep modules focused and single-purpose; make Init() idempotent.
- Use goroutines in Start() for background work; respect context timeout in Stop().
- HealthCheck() must be fast (< 2s); log all lifecycle events. It feeds the readiness probe (`/ready` on the health port), so check only this pod's own resources.
- Models live in `internal/models` and stay pure (no DB hooks/tags) when DB is not in use; when database is enabled (Bun), models include Bun struct tags and hooks for UUID/status/timestamps.
- See `docs/MODULE_DEVELOPMENT.md` for detailed guide.

### gRPC Module
- Optional; enabled via `grpc.enabled=true` in config.
- Config struct: `config.GRPCConfig` (`grpc.*` keys), defaults in `config/init.go`.
- Module implementation: `internal/grpc/` (Init/Start/Stop/HealthCheck).
- Handler registration is uncommented in `internal/grpc/module.go` (`registerHandlers`).
- Health: standard `grpc.health.v1` service registered automatically.
- Middleware: logging + recovery (panics reported via the optional Sentry module). Logging at Info for requests, Error for failures.
- Proto conversions live in `internal/grpc/` (keep models free of proto deps).
- The bundled example API is `api/proto/userservice` (imported as `<module>/api/proto/userservice`). Shared protocols are added under `protocols/` via subtree and generated with a `go_package_prefix` override (`buf.gen.yaml`) so they import as `<module>/protocols/...`.

### Protobuf Workflow
- Targets in Makefile:
  - `make tools`: install pinned buf, protoc-gen-go, protoc-gen-go-grpc, swagger into `./bin` (automatic).
  - `make proto-setup PROTO_REPO=<url>`: add protocols as subtree at `protocols/` (clean working tree required).
  - `make proto-update`: update subtree.
  - `make generate-proto` (aliases `proto-generate-all`, `buf-generate-all`): generate `api/proto` and `protocols/` (buf).
  - `make proto-generate PROTO_PACKAGE=<name>`: generate `protocols/<name>` only (buf).
  - `make buf-lint`: lint protos with Buf.
  - `make buf-breaking`: check `protocols/` breaking changes vs main.
  - `make proto-clean`: remove generated `.pb.go` files.
  - `make test-grpc`: run gRPC package tests (unit + integration).
- Generated files are ignored (.gitignore). Pull the shared protocols repo via subtree before generating.

### gRPC Handler Patterns
- Implement handlers under `internal/grpc/` for your services.
- Depend on `service.IService`; validate inputs; return gRPC status errors.
- Register services in `registerHandlers()`.
- Add conversion helpers under `internal/grpc/` for model↔proto mappings.

### gRPC Client Module
- Named clients: one per peer service, configured under `grpc_clients.<name>.*` (env `GRPC_CLIENTS_<NAME>_<FIELD>`, e.g. `GRPC_CLIENTS_WAITLIST_ADDRESS`). None by default; a declared client is enabled (set `enabled: false` to switch one off) and needs an `address`.
- Per-client fields: `address`, `enabled` (default true), `timeout` (default `30s`, default deadline for unary calls without one), `keep_alive.{time,timeout,permit_without_stream}` (`10s`, `1s`, true).
- Config struct: `config.GRPCClientConfig`; `Scheme.GRPCClients map[string]*GRPCClientConfig`. Defaults are set per name by `config.RegisterGRPCClients(os.Environ())` (called in `cmd/root` before `Unmarshal`), because viper cannot discover map keys from env on its own. Names match `^[a-z][a-z0-9_]*$` and must not end in `_keep_alive` or `_tls`; an unknown field is a startup error, in env (`GRPC_CLIENTS_*`) and in the config file (`grpc_clients.<name>.*`, including `tls.*`; `grpc.tls` and `grpc_client.tls` keys, in the file and in `GRPC_TLS_*` / `GRPC_CLIENT_TLS_*` env, are checked by `config.ValidateTLSKeys(os.Environ())`).
- `Scheme.EnabledGRPCClients()` returns enabled clients and validates them; it maps the deprecated single `grpc_client.*` (when enabled) to the client `users` unless `grpc_clients.users` exists.
- Module: `internal/grpcclient.Module` is one named connection; `Name()` is `grpc-client:<name>`, so each client has its own lifecycle and health check in the module manager and `/health`.
- Concurrency: `Clients` is immutable after `NewClients` and safe for concurrent use; each `Module` guards its connection with a lock.
- Lookup: `grpcclient.Clients` holds the modules (`App.GRPCClients()`); fetch a typed client with `grpcclient.Client(clients, "<name>", <pb>.New<Service>Client)`. Errors: `ErrClientNotConfigured` (unknown/disabled name), `ErrNotInitialized` (before Init / after Stop).
- Registration: infrastructure level (after database, before service) in `registerGRPCClients()`; modules sorted by name; initialized before transports so wiring can fetch stubs.
- Health check: fails only when the client is not initialized or shut down, never because the peer is unreachable (avoids cascading unhealthy status); calls then fail with `Unavailable`.
- Graceful shutdown: `Stop()` closes the connection; idempotent.
- Transport: plaintext by default; per-client TLS/mTLS via `grpc_clients.<name>.tls.*` (see gRPC TLS / mTLS below).
- Example domain client: `grpcclient.UserClient` (on the `users` client) wraps `pkg/userservice` (proto types only, `NewFromConn`) and converts to `internal/models`; it implements `grpcclient.IClient` (domain methods only). HTTP module receives `grpcclient.IClient` (nil when `users` is not configured → 503).
- Mock: `internal/grpcclient/mock.GRPCClient` implements `IClient`. Generated stubs are interfaces; fake them directly in handler tests.

### gRPC TLS / mTLS
- Shared `config.TLSConfig` (`enabled`, `cert_file`, `key_file`, `ca_file`, `require_client_cert` (server, default true), `server_name` (clients), `reload_interval` (default "30s")) under `grpc.tls`, `grpc_client.tls`, `grpc_clients.<name>.tls`; off (plaintext) by default. Named-client TLS keys are in `grpcClientDefaults` (strict, file and env); server keys in `grpcServerTLSDefaults` (`config/tls.go`, file keys checked strictly); `server_name` on a server and `require_client_cert` on a client fail Init.
- `pkg/tlsreload`: transport-agnostic `Reloader` (re-reads cert/key/CA on handshake at most once per interval, content-compared, keeps previous material on errors); `ServerConfig(clientAuth, nextProtos...)` uses `GetConfigForClient`, `ClientConfig(serverName)` uses `GetClientCertificate`. TLS 1.2 minimum.
- `internal/tlsconfig`: validates `config.TLSConfig` and builds reloaders (`NewServerReloader`, `NewClientReloader`, `ClientAuth`); validation errors fail Init.
- gRPC server: `serverCredentials` in `internal/grpc/server.go`; clients: `transportCredentials` in `internal/grpcclient/credentials.go` (per-handshake TLS config), used by `dialOptions` in `internal/grpcclient/module.go` (the single place client credentials are set).
- Tests generate certs with `pkg/tlsreload/tlstest` into `t.TempDir()`; no fixtures committed.

### gRPC Client Patterns
- Prefer generated stubs from `grpcclient.Client(...)` for new peers; add a domain wrapper (like `UserClient` + conversions) only when transports should see domain types.
- Keep client names in constants next to the wiring; fetch stubs once during wiring in `internal/application.go`, not per request.
- Separation: pkg works with proto types only; conversions live in `internal/grpcclient/conversions.go`.
- Handler patterns: handlers decide strategy (external only, local only, fallback, aggregate); currently external only with 503 if unavailable.
- Service independence: the example service layer has no external client dependencies; inject a stub into a service when it needs one.
- Error mapping: domain client wraps gRPC errors with context; handlers check errors and map to HTTP status.
- Timeout: connection applies the client `timeout` to unary calls without a deadline; set a deadline on ctx for other values and for streams.
- Testing: `mock.GRPCClient` or a fake stub for handler tests; lifecycle/lookup tests can dial a local `grpc.NewServer()` on `127.0.0.1:0`.

### Adding a New External Service Client
1. Add the proto to the shared protocols repo and pull it (`make proto-update`), then `make generate-proto`.
2. Configure the client: `GRPC_CLIENTS_<NAME>_ADDRESS=<host:port>` (or `grpc_clients.<name>.address`). No config code is needed.
3. In `internal/application.go`, after the client modules are initialized, fetch the stub: `grpcclient.Client(app.grpcClients, "<name>", <pb>.New<Service>Client)`; decide whether a missing client is fatal or optional.
4. Inject the stub (an interface) into the transport or service that needs it; handle a nil client gracefully (return 503).
5. Optional: domain wrapper in `internal/grpcclient/` with conversions (see `users.go`), plus a mock.
6. Add tests: fake stub or mock for handler tests, conversion tests.
7. Document the client name and env vars in README.md.

### HTTP Module
- Optional; enabled via `http.enabled=true` in config.
- Config struct: `config.HTTPConfig` (`http.*` keys), defaults in `config/init.go`.
- Module implementation: `internal/http/` (Init/Start/Stop/HealthCheck).
- Uses go-swagger for spec-first API development (Swagger 2.0 format).
- API spec: `api/swagger.yaml`; generated server code in `internal/http/server/` (gitignored).
- Middleware chain (justinas/alice): Recovery → Logger → CORS → RateLimit → Handler.
- Auth: JWT validation in `internal/http/auth/auth.go`; mock mode for local dev with `http.mock_auth=true`.
- Handler pattern: struct with dependencies → `Handle(w http.ResponseWriter, r *http.Request)` method.
- Error mapping: service errors map to HTTP status (ErrNotFound → 404, ErrInvalidInput → 400, ErrRepositoryUnavailable → 503).
- Model conversions: `internal/http/formatter/` package converts domain models ↔ API models (generated from swagger).
- Health: `GET /api/v1/health` and the unversioned alias `GET /health` return 200, or 503 when any module's `HealthCheck` fails (via `module.Manager.HealthCheckAll`). Not rate limited.
- Server: plain `net/http.Server` (the go-swagger generated server runtime is not used); listen errors fail `Start`, later serve errors are reported via `module.Failer` and stop the app with a non-zero exit.

### Swagger Workflow
- Targets in Makefile:
  - `make swagger-validate`: validate `api/swagger.yaml` spec.
  - `make generate-api`: generate server code from spec (creates `internal/http/server/` and `internal/http/models/`).
  - `make swagger-clean`: remove generated code.
  - `make test-http`: run HTTP package tests (unit + integration).
- Generated files are ignored (.gitignore). Edit `api/swagger.yaml` then regenerate with `make generate-api`.
- Use Swagger 2.0 format (not OpenAPI 3.0); go-swagger doesn't support OpenAPI 3.0 yet.

### HTTP Handler Patterns
- Implement handlers in `internal/http/handlers/` as structs with dependencies.
- Handler struct pattern:
  ```go
  type GetUserHandler struct {
      service service.IService
      log     *logrus.Logger
  }
  
  func NewGetUserHandler(svc service.IService, log *logrus.Logger) *GetUserHandler {
      return &GetUserHandler{service: svc, log: log}
  }
  
  func (h *GetUserHandler) Handle(w http.ResponseWriter, r *http.Request) {
      // Extract params, validate, call service, convert response
  }
  ```
- Register handlers in `internal/http/module.go` → `setupRoutes()`.
- Use `DefaultError(w, code, msg)` helper for error responses.
- Convert models with formatters: `formatter.UserToAPI(domainUser)` → API model.
- Validate inputs; return 400 for invalid input, 404 for not found, 503 for service unavailable.
- Log errors with context; use structured logging (logrus).

### HTTP Error Handling
- Service layer returns sentinel errors (`service.ErrNotFound`, `service.ErrInvalidInput`, `service.ErrRepositoryUnavailable`).
- HTTP handlers map errors to status codes:
  - `service.ErrNotFound` → 404 Not Found
  - `service.ErrInvalidInput` or `models.ValidationError` → 400 Bad Request
  - `service.ErrRepositoryUnavailable` → 503 Service Unavailable
  - Other errors → 500 Internal Server Error
- Use `errors.Is()` to check error types; log internal errors, return generic messages to client.
- Example handler error mapping:
  ```go
  user, err := h.service.GetUserByEmail(ctx, email)
  if err != nil {
      if errors.Is(err, service.ErrNotFound) {
          DefaultError(w, http.StatusNotFound, "User not found")
          return
      }
      if errors.Is(err, service.ErrRepositoryUnavailable) {
          DefaultError(w, http.StatusServiceUnavailable, "Service temporarily unavailable")
          return
      }
      h.log.Errorf("get user by email: %v", err)
      DefaultError(w, http.StatusInternalServerError, "Internal server error")
      return
  }
  ```

### HTTP Authentication
- JWT validation in `internal/http/auth/auth.go` via `Authenticate()` middleware.
- Production: validates JWT signature, checks expiration, extracts claims (user ID, email, admin flag).
- Development: use `http.mock_auth=true` to bypass validation (accepts any Bearer token).
- Auth service integration: detailed TODO in `auth.go` for future external auth service integration.
- Protected routes: apply `Authenticate()` middleware in handler chain.
- Claims stored in request context; retrieve with `auth.GetUserID(r)`, `auth.GetEmail(r)`, `auth.IsAdmin(r)`.

### HTTP Middleware
- Recovery: catch panics, log stack trace, report to the `ErrorReporter` (Sentry, optional), return 500.
- Logger: log request method, path, duration, status code; Info for 2xx/3xx, Error for 4xx/5xx.
- CORS: configurable origins/methods/headers via `http.cors.*` config; preflight support.
- RateLimit backends: `http.rate_limit.backend` = `memory` (default, per replica) or `redis` (shared; GCRA Lua script via the Redis module client, keys prefixed `http.rate_limit.redis.key_prefix`, default `rl:`; `redis.enabled` required, validated in Init). `http.rate_limit.fail_open` (default true) allows on Redis errors, else 503. HTTP `HealthCheck` never checks Redis (readiness reflects the pod; the redis module reports Redis). Code: `middlewares.NewRateLimiter` (`rate_limit*.go`).
- Rate limit keys: per client IP and optional session id (`http.rate_limit.session.header|cookie`, both must allow) in the middleware (before auth), plus per user ID after auth via an `APIAuthorizer` wrapper (`internal/http/ratelimit.go`, 429/503 as go-openapi errors). Keys include the route: `http.rate_limit.routes.<name>` matched by `match: "METHOD /swagger/path"` or operationId; unlisted routes share the default `requests_per_sec`/`burst`. Register operationIds in `config.RateLimitRoutes()` so env vars bind. 429 sets `Retry-After`; `X-RateLimit-Limit`/`-Remaining` on limited responses.
- Client IP: `internal/http/clientip` (reusable `Resolver`): TCP peer by default; `http.rate_limit.client_ip_header` (default empty; e.g. `Ali-Cdn-Real-Ip`, set explicitly only when the proxy overwrites it) only when the peer is in `http.rate_limit.trusted_proxies`; `X-Forwarded-For` (right-most untrusted hop) only with `http.rate_limit.trust_forwarded_for=true`. `trusted_proxies` without a header or `trust_forwarded_for` fails Init. Idle memory limiters evicted after `http.rate_limit.idle_ttl` once their bucket has refilled; health endpoints exempt.
- Chain with justinas/alice: `alice.New(Recovery(reporter), Logger(), CORS(), RateLimit()).Then(handler)`.
- Add new middleware in `internal/http/middlewares/`; register in module's `setupRoutes()`.

### HTTP Testing
- Test handlers with mock service implementing `service.IService`.
- Use `httptest.NewRecorder()` and `httptest.NewRequest()`.
- Table-driven tests for branches (success, not found, invalid input, service error).
- Test middleware with chained handlers; verify headers, status codes, response bodies.
- Test module lifecycle (Init/Start/Stop/HealthCheck) with mock config.
- Run with `make test-http` or `go test ./internal/http/...`.
- Example handler test:
  ```go
  func TestGetUserHandler_Success(t *testing.T) {
      mockSvc := &MockService{
          GetUserByEmailFunc: func(ctx context.Context, email string) (*models.User, error) {
              return &models.User{ID: uuid.Must(uuid.NewV4()), Email: email}, nil
          },
      }
      handler := NewGetUserHandler(mockSvc, logger.Log())
      req := httptest.NewRequest(http.MethodGet, "/users?email=test@example.com", nil)
      w := httptest.NewRecorder()
      handler.Handle(w, req)
      if w.Code != http.StatusOK {
          t.Errorf("expected 200, got %d", w.Code)
      }
  }
  ```

### WebSocket Module
- Optional; enabled via `websocket.enabled=true` in config.
- Config struct: `config.WebSocketConfig` (`websocket.*` keys), defaults in `config/init.go`.
- Module implementation: `internal/websocket/` (Init/Start/Stop/HealthCheck).
- Uses `gorilla/websocket` library for WebSocket protocol support.
- Features: pub/sub with rooms, broadcasting, connection limits.
- Health: `GET /health` endpoint returns client/room counts.
- Service integration: handlers have access to `service.IService` for business logic.

### WebSocket Architecture
- Hub pattern: central `Hub` manages all client connections and message routing.
- Client: represents individual WebSocket connection with read/write goroutines.
- Room: named channel for pub/sub; clients subscribe/unsubscribe to rooms.
- Messages: JSON format with `type`, `room`, `data`, `timestamp` fields.

### WebSocket Message Types
- Client → Server: `subscribe`, `unsubscribe`, `publish`, `broadcast`, `ping`.
- Server → Client: `connected`, `subscribed`, `unsubscribed`, `message`, `error`, `pong`.

### WebSocket Configuration
```yaml
websocket:
  enabled: true
  host: "0.0.0.0"
  port: 8082
  max_message_size: 512000  # 500KB
  ping_interval: "54s"
  pong_wait: "60s"
  limits:
    max_connections: 10000
    max_connections_per_room: 1000
```

### WebSocket Testing
- Test module lifecycle with `go test ./internal/websocket/...`.
- Integration tests use real WebSocket connections via `gorilla/websocket` client.
- Test pub/sub: connect multiple clients, subscribe to room, verify message delivery.
- Health check: `curl http://localhost:8082/health`.
- Manual testing: `wscat -c ws://localhost:8082/ws`.

### WebSocket Custom Handlers
- Extend `HandleMessage()` in `internal/websocket/handlers.go` for custom message types.
- Use `RegisterCustomHandler(msgType, handler)` for modular handler registration.
- Access service layer via `h.service` for business logic in handlers.
- See `docs/WEBSOCKET_GUIDE.md` for detailed patterns.

### Redis Module
- Optional; enabled via `redis.enabled=true`. Config: `config.RedisConfig` (`redis.*` keys: address, username, password, db,
  pool_size, min_idle_conns, dial/read/write_timeout, tls.enabled, tls.ca_file, tls.server_name, require_on_start),
  defaults in `config/init.go`.
- Module: `internal/redis/` (go-redis v9). Init PINGs (fails startup if unreachable unless `require_on_start=false`);
  HealthCheck fails only when not initialized/closed (no PING; readiness never reflects upstream health); `Ping(ctx)` for
  diagnostics; Stop closes (idempotent, race-free via atomic pointer). `ContextTimeoutEnabled` so ctx deadlines bound I/O.
- Registered by `app.registerRedis()` (infrastructure, before service); returns `redis.UniversalClient` or nil when disabled.
- Injected via options: `service.WithRedis(client)`, `httpmod.WithRedis(client)`; always nil-check before use.
- TLS always verifies the server certificate (system roots or `tls.ca_file`); no insecure-skip option.
- Tests: `github.com/alicebob/miniredis/v2` (in-process); docker-compose has a `redis` service for local dev.

### NATS JetStream Module
- Optional; enabled via `nats.enabled=true`. Config struct `config.NATSConfig` (`nats.*` keys), defaults in `config/init.go`.
- Implementation: `internal/nats/` (package `nats`; import as `natsmod`, nats.go is imported as `natsgo`). Uses the `jetstream` package, not legacy `JetStreamContext`.
- Keys: `url` (comma-separated), `name`, `user`/`password`/`token`/`creds_file` (at most one method; prefer creds), `tls.ca_file`/`tls.cert_file`/`tls.key_file`, `connect_timeout`, `reconnect_wait`, `max_reconnects` (-1 forever), `publish_timeout`, `publish_retries`, `publish_retry_wait`, `nak_delay`; lists `streams[]` (name, subjects, retention, max_age, storage, replicas, duplicates) and `consumers[]` (stream, durable, filter_subject, ack_wait, max_deliver, backoff, max_ack_pending, workers) are config-file only.
- Init creates/updates streams and consumers (`CreateOrUpdateStream/Consumer`); registered in `registerNATS` (infrastructure, before service); `app.NATS()` is nil when disabled; inject `*nats.Module` or `nats.Publisher` via constructors.
- `Publish(ctx, subject, data, opts...)`: retries with exponential backoff, same `Nats-Msg-Id` for every attempt (`WithMsgID` for a stable key). Publish-after-commit can lose the event if the process dies between commit and publish (outbox caveat, documented in `docs/NATS_GUIDE.md`).
- Workers: `RegisterHandler(stream, durable, handler)` before Start. `nil` → Ack; error → NakWithDelay (consumer backoff or `nak_delay`); `nats.Permanent(err)`, panic, or `max_deliver` reached → Term. Handlers must not ack themselves.
- Trace context: injected/extracted via `otel.GetTextMapPropagator()` in message headers; consumer span from global tracer.
- `EnsureStream(ctx, config.NATSStreamConfig)` / `EnsureConsumer(ctx, config.NATSConsumerConfig)`: same parsing/validation as the config lists; call after Init (consumer: before Start) for names built from service config/env (e.g. `NATS_STREAM_ORACLE_PHOTO`).
- Messages carry ids only (e.g. `{"id":"..."}`); workers load the rest from the DB. Never put sensitive fields in a message.
- Handlers must be idempotent (at-least-once); handler errors must not contain payload values (logged, span status, Term reason).
- Handler panics are logged with `debug.Stack()` and the panic value's type (never the value) and Term'd.
- URLs are logged via `redactURLs` (userinfo replaced); never log `config.URL` directly.
- HealthCheck: own state only (fails before Init or when the connection is closed, not during reconnect); `Ping(ctx)` checks reachability. docker-compose has a `nats` service (`-js`, monitoring 8222).
- Tests: embedded `nats-server` (JetStream, `t.TempDir()` store, random port); `go test -race ./internal/nats/...`.

### Health Port (Kubernetes probes)
- Module: `internal/health/`; own plaintext `http.Server`, separate from the HTTP API module (which may use mTLS). Off by default: `health.enabled` / `HEALTH_ENABLED`, `health.port` / `HEALTH_PORT` (8081), `health.host`, `health.shutdown_delay`, `health.readiness_exempt`.
- `GET /health` (liveness): 200 while the process runs, also during the shutdown drain (it stops answering when the listener closes). Checks for `/ready` run concurrently with a 1s budget (`module.Manager.HealthCheckAll` returns by the ctx deadline even if a check hangs). `health.shutdown_delay` is at most 30s; StopAll gets its own 30s after it. `GET /ready` (readiness): 200 only when every registered module's `HealthCheck` passes; 503 once `module.Manager.BeginShutdown()` runs (App.Stop calls it before stopping anything).
- Registered first in `registerModules()` so it starts first and stops last. Don't register modules before it.
- Readiness = the pod's own state. Never make a module's `HealthCheck` depend on a peer service (gRPC clients report healthy unless shut down). For a dependency whose outage the pod tolerates (fail-open cache), implement `ReadinessExempter` (`ReadinessExempt() bool`) or list the module in `health.readiness_exempt`.
- JSON bodies hold per-module status only; never put error text or secrets in them.
- Not part of the Kubernetes Service; only the kubelet talks to it. WebSocket defaults to 8082 so the two never clash.

### Sentry Module
- Optional; enabled via `sentry.enabled=true` (`SENTRY_ENABLED`). Config struct: `config.SentryConfig` (`sentry.*` keys), defaults in `config/init.go`.
- Keys: `sentry.dsn` (required when enabled), `sentry.environment` (empty = `env`), `sentry.sample_rate` (default 1.0, `(0,1]`), `sentry.traces_sample_rate` (default 0; errors only, tracing is OpenTelemetry's job).
- Module implementation: `internal/sentry/` (own `Hub`, no global SDK state); registered and initialized right after the health port in `registerModules` (`app.registerSentry`), so it stops after every module but the health port and flushes events in `Stop` within the shutdown ctx.
- Readiness: `HealthCheck` only checks that the client is initialized (never calls the Sentry API), so a Sentry outage never fails `/ready`.
- Release = `pkg/version` tag (ldflags; `vX.Y.Z` from the release workflow, same as the image tag).
- Abstraction: `internal/reporter.ErrorReporter` (`CaptureException(ctx, err)`, `Recover(ctx, recovered)`); `reporter.Nop`/`OrNop` when disabled. Never call the Sentry SDK directly from other packages.
- Wiring: `module.Manager.SetErrorReporter` (runtime failures, Start/Stop errors), `http.Module.SetErrorReporter` (Recovery middleware), `grpc.Module.SetErrorReporter` (recovery interceptor), `nats.Module.SetErrorReporter` (handler panics, type only, tags `nats.stream`/`nats.durable`); init errors captured in `App.Init`.
- Request scope: recovery handlers attach `reporter.WithScope(ctx)`; inner layers add data with `reporter.SetUserID`/`reporter.SetTag` (HTTP sets the user ID from the JWT principal in `APIAuthorizer`). Only an opaque user ID, never email/name.
- Privacy: SDK data collection disabled (`SendDefaultPII` off); `BeforeSend` and `BeforeSendTransaction` drop request bodies, cookies, headers, query strings, URL userinfo and breadcrumbs (also disabled via `BeforeBreadcrumb`) and reduce the user to its ID. `Recover` sends errors/strings as is and other panic values as their type only. `http.path` is the swagger route template (`reportedRoute` in `internal/http/module.go`). gRPC recovery returns a fixed `internal server error`.
- Error messages and panic strings are sent as is: never put personal data or user input in them (wrap with IDs). Services redact via `sentrymod.WithEventFilter(fn)` options to `NewModule` in `registerSentry`; filters run after the scrubber and may rewrite or drop (return nil) events.
- Testing: `internal/reporter/reportertest.Recorder` for components; `internal/sentry` tests use a fake `sentry.Transport`.

### Repository Layer with Bun
- Uses Bun (`github.com/uptrace/bun`) with the native `pgdriver` + `pgdialect`; go-pg is no longer used.
- Repository module wraps `*bun.DB` (over `database/sql`) and implements `IRepository`; `PostgresRepository` holds a `bun.IDB` (DB or Tx).
- Located in `internal/repository/`; registered only when `database.enabled=true`.
- Models embed `bun.BaseModel` (`bun:"table:users,alias:u"`), use Bun tags (`bun:"column"`) and hooks: `BeforeAppendModel` (switch on `*bun.InsertQuery`/`*bun.UpdateQuery`) and `AfterScanRow`.
- Status enums: dual fields (`Status UserStatus bun:"-"` + `StatusSQL string bun:"status,notnull"`); hooks convert between enum and string.
- UUIDs: UUIDv7 (`uuid.NewV7()`, gofrs/uuid) generated in the insert hook when nil.
- Timestamps: `timestamptz` columns; insert hook sets `created_at`/`updated_at` (UTC) when zero, update hook refreshes `updated_at`; DB trigger also updates `updated_at`.
- Migrations: golang-migrate files in `db/migrations/`, embedded into the binary (`db/migrations/embed.go`) and applied with `<binary> migrate up|down N|version|force V` (`cmd/migrate`, `internal/dbmigrate`); create with `make migrate-create NAME=<name>`; run locally with `make migrate-up`.
- A service without a database deletes `db/migrations`, `cmd/migrate`, `internal/dbmigrate`, the `migrate.Cmd(app)` registration in `cmd/` and the compose `migrate` service.
- `000002_users_table` and `000003_users_timestamptz` are the users example: a service that replaces the users table deletes both (and adds its own tables from `000002`).
- Connection config: pgdriver options from `database.host`, `database.port`, `database.user`, `database.password`, `database.name`, `database.ssl_mode` (TLS always set explicitly); pool via `max_open_conns`, `max_idle_conns`, `conn_max_lifetime` on `*sql.DB`.
- Health check: `SELECT 1` via `db.ExecContext(ctx, ...)` in module `HealthCheck` (also run during `Init`).
- Graceful shutdown: `db.Close()` in module `Stop`; guard nil before closing; Stop is idempotent.
- Query patterns: `db.NewSelect().Model(m).Where(...).Scan(ctx)` for reads; `db.NewInsert().Model(m).Returning("*").Exec(ctx)` for creates.
- Error handling: wrap with context (`fmt.Errorf("action: %w", err)`); check `errors.Is(err, sql.ErrNoRows)` for not-found.
- UserGetter pattern: enum with `Get(query *bun.SelectQuery, model *Model)`; apply `WherePK()` or `Where("?TableAlias.? = ?", bun.Ident(col), v)`.
- pgvector: opt-in only, docs-only example in `docs/examples/pgvector/` (migration SQL + `Document` model + copy steps); not in `db/migrations`, `internal/models` or `go.mod`. The `vector` extension is created by infra/DB bootstrap; the example migration only checks `pg_extension`. No default migration creates the extension (`TestNoPgvectorByDefault`). docker-compose/CI use `pgvector/pgvector:0.8.1-pg16`.
- TLS/timeouts: `database.ssl_mode` (disable/require/verify-ca/verify-full), `database.ssl_root_cert` (PEM CA for verify-ca/verify-full, e.g. RDS), `database.dial_timeout`/`read_timeout`/`write_timeout` (pgdriver; defaults 5s/10s/5s). Shared with `migrate` via `repository.OpenSQLDB`, except that `migrate` uses `database.migrate_timeout` (default 15m) for reads and writes. `migrate` without a valid subcommand exits non-zero.
- Privacy: repository logs/errors carry the user UUID only, never the email.
- `AfterScanRow` skips the status parse when `status` was not selected (`StatusSQL == ""`).
- Tests: hooks/getter tests run without a DB (`query.String()` on an unconnected `bun.DB`); integration tests in `internal/repository/integration_test.go` and `internal/dbmigrate` run only with `TEST_DATABASE_URL` set. CI sets it: a Postgres service, migrations up → down -all → `migrate up` as a non-superuser (CREATEDB) owner role, then `make test`.

### Database Migrations
- Migrations use golang-migrate as a library: `db/migrations/*.sql` are embedded (`embed.go`) and the `migrate` subcommand applies them with the repository's `database.*` config (incl. `ssl_mode`). The golang-migrate CLI (`make migrate-install`) is only used by `migrate-create` and `migrate-drop`.
- Migration files live in `db/migrations/` with sequential numbering (`000001`, `000002`, ...).
- `000001`-`000003` are the template's example; `000002` and `000003` are the users example — replace both. After template sync the service owns the numbering; the template does not add numbered migrations that alter service tables (examples go under `docs/examples/`).
- `000003` (`ALTER COLUMN ... TYPE timestamptz`: table rewrite under ACCESS EXCLUSIVE, assumes the server TimeZone was UTC) is a template exception; services with data use expand/contract (new column, backfill, switch, drop).
- Each migration has `.up.sql` (forward) and `.down.sql` (rollback) files.
- Schema uses PostgreSQL ENUM `user_status` ('active', 'deleted'); DB trigger updates `updated_at` column.
- Create migrations with `make migrate-create NAME=<descriptive_name>`; always test down migrations.
- Apply migrations with `make migrate-up`; rollback with `make migrate-down` (`N=<n>` for more); check version with `make migrate-version`; recover with `make migrate-force VERSION=<n>`. All of them run `go run ... migrate ...`.
- Use `make migrate-drop` (with confirmation) to drop all tables during local development only.
- Never modify applied migrations; create new migrations to fix issues.
- Use `IF EXISTS`/`IF NOT EXISTS` for idempotent migrations safe to re-run.
- Production: run `<image> migrate up` as a separate Job before the new version starts (e.g. Argo CD PreSync); docker-compose runs the same command in its `migrate` service.

### Adding a New Module
1. Define config struct in `config/scheme.go` when the module is configurable; skip if always-on.
2. Add defaults in `config/init.go` for all config fields you add.
3. Implement `module.Module` interface in `internal/<name>/module.go`.
4. Register in `internal/application.go` → `registerModules()` in dependency order (infrastructure → business logic → transports).
5. Wire dependencies via constructor injection; pass nil for optional deps and document behavior.
6. Add tests for module lifecycle (Init/Start/Stop/HealthCheck) and dependency handling.
7. Document in README.md and MODULE_DEVELOPMENT.md.

### Module Best Practices
- Registration order: Infrastructure (DB, cache, queue) → Business logic (repos, services) → Transport (HTTP, gRPC).
- Constructor injection for dependencies: `NewModuleB(cfg, moduleA)`; avoid service locators/globals.
- Non-blocking Start: use `go m.runWorker(ctx)` for long-running operations.
- Graceful Stop: select on done channel and ctx.Done() with timeout.
- Error wrapping: use `fmt.Errorf("action: %w", err)` for context.

## Documentation
- Update README when adding features, flags, or envs.
- Keep AGENTS.md in sync with build/test/tool changes.
- If adding scripts to `scripts/`, document purpose and invocation here and in README.
- Comment exported types and functions; keep TODOs actionable.
- Keep examples minimal and runnable where possible.

## Style preferences
- Favor small, composable functions.
- Validate inputs early; return fast on error.
- Avoid mutating arguments when not obvious.
- Prefer `const` over `var` when values fixed.
- Keep public surface area lean; expose only needed types.
- Avoid over-engineering; simplicity first.

## Development Workflow
- Format: `gofmt` (used via go tooling).
- Lint: `make lint` (pinned golangci-lint v2; see `.golangci.yml`) or `make lint-docker`.
- Vulnerabilities: `make vuln` (pinned govulncheck).
- Tests: `make test` (`go test -race ./...`); single test example `go test ./cmd/root -run TestInitializeConfig -count=1`.
- Build: `make build` (CGO disabled; ldflags inject version info).
- Deps: `make tidy` after changes; `make update` to bump modules.

## Docker
- Dockerfile: multi-stage build (golang:1.26.x builder pinned by digest → scratch, non-root); runs `make tools`, `make generate`, `make build`, so it builds from a fresh clone.
- Binary name in Dockerfile COPY/ENTRYPOINT must match Makefile `APP` variable.
- Current binary: `/microservice-template` (synced with `APP:=microservice-template`).
- `make rename` updates Dockerfile automatically.
- Build: `docker build -t microservice-template .`; `--build-arg VERSION=vX.Y.Z` overrides the embedded version tag (`make build TAG=...`), otherwise it comes from `git describe` when `.git` is in the context.
- Run: `docker run --rm microservice-template` (defaults to `serve`).
- Best practices: use `.dockerignore` to reduce context; multi-stage keeps final image minimal.
- Cross-compilation: override `GOOS`/`GOARCH` on `make build` before docker build if needed.

## Scripts
- `scripts/rename.sh`: automated project rename; invoked via `make rename NEW_NAME=...`.
- `scripts/template-sync.sh`: template sync helper (setup/status/diff/sync) used by Makefile targets.
- `scripts/sync-swagger-api.sh`: after `make generate-api`, rewrites the swagger API type in `internal/http/module.go` to the name go-swagger generated.
- Rename validates the module path (regex + `go mod edit`); updates go.mod, imports, Makefile vars, entrypoint, CLI `Use`, Dockerfile, docs; optional git remote update; runs `go mod tidy`.
- New scripts: add to `scripts/`, make executable, document purpose and invocation here and in README.

## Template Synchronization (for downstream repos)
- One-time setup: `make template-setup` (adds `template` remote, fetches, creates `.template-version`).
- Check updates: `make template-status`; summary diff: `make template-diff` (optionally with tag).
- Sync updates: `make template-fetch` then `make template-sync` (optionally with tag ref).
- After sync: resolve conflicts if any, run `make test`/`make build`, commit separately (e.g., `chore: sync from template vX.Y.Z`).
- Likely conflict files: README.md, AGENTS.md, config/scheme.go, config/init.go, internal/application.go, Makefile.
- Syncing past the named gRPC clients change: replace `GRPC_CLIENT_*` env with `GRPC_CLIENTS_USERS_*` (old keys still work, deprecated); `grpcclient.NewModule` now takes a name; `grpcclient.IClient` lost its lifecycle methods; the module/health key `grpc-client` became `grpc-client:users` (one `grpc-client:<name>` per client).

## CI/CD
- Workflows: `.github/workflows/ci.yml` and `.github/workflows/release.yml`.
- CI: lint/test/build on PRs and `main` via `make lint`, `make test`, `make build`.
- Release: reruns lint/test/build, computes the next semver tag `vX.Y.Z` from conventional commits (full messages, so `* feat: ...` lines in a squash body count; rules in `scripts/semver-bump.sh`, tests in `scripts/test-semver.sh`), creates the GitHub release on `main`, then (optional) pushes the image to `vars.REGISTRY`/`vars.REGISTRY_NAMESPACE` with `secrets.REGISTRY_USERNAME`/`REGISTRY_PASSWORD` under the same tag, and (optional) commits `image.tag` to a GitOps repo (`vars.DEPLOY_REPO`, `secrets.DEPLOY_TOKEN`, default path `staging/<service>/values.yaml`). Unconfigured steps skip with a notice. See README "Releases and images".
- Branch protection recommended: require CI checks (`lint`, `test`, `build`) to pass before merging to `main` and limit direct pushes.

## Versioning
- `Makefile` injects name/tag/commit/branch/remote/build date into `pkg/version` via ldflags.
- `pkg/version` formats multi-line version output; handles unspecified values.
- Protocols: source from `https://github.com/andskur/protocols-template.git` via subtree; generate locally with Buf or protoc.

## Extending the template
- Add config: update `config/scheme.go`, defaults in `config/init.go`, bind flags in `cmd/root`; test bindings.
- Add commands: create `cmd/<name>` with `cobra.Command`, register on root in entrypoint.
- Add runtime logic: implement `App.Init/Serve/Stop` with proper shutdown; use contexts.
- Add tests: follow table-driven patterns; reset global state (Viper) in `t.Cleanup`.

## When unsure
- Ask for clarification via issues/PR description.
- Default to Go community conventions when unspecified.
- Keep changes minimal and reversible.
- Run lint/tests before submitting changes.
- If adding tools or scripts to `scripts/`, document invocation and purpose in this file.
