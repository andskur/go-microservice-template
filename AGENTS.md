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
- Local stack helpers: `make compose-up`, `make compose-down`, `make compose-restart` (Postgres + migrations).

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
- HealthCheck() must be fast (< 2s); log all lifecycle events.
- Models live in `internal/models` and stay pure (no DB hooks/tags) when DB is not in use; when database is enabled with go-pg, models include go-pg struct tags and hooks for UUID/status/timestamps.
- See `docs/MODULE_DEVELOPMENT.md` for detailed guide.

### gRPC Module
- Optional; enabled via `grpc.enabled=true` in config.
- Config struct: `config.GRPCConfig` (`grpc.*` keys), defaults in `config/init.go`.
- Module implementation: `internal/grpc/` (Init/Start/Stop/HealthCheck).
- Handler registration is uncommented in `internal/grpc/module.go` (`registerHandlers`).
- Health: standard `grpc.health.v1` service registered automatically.
- Middleware: logging + recovery (no Sentry) + auth metadata policy (`x-auth-*` stripped unless `grpc.trust_auth_metadata=true`). Logging at Info for requests, Error for failures.
- Proto conversions live in `internal/grpc/` (keep models free of proto deps).
- The bundled example APIs are `api/proto/userservice` and `api/proto/authservice` (auth contract example), imported as `<module>/api/proto/<name>`. Shared protocols are added under `protocols/` via subtree and generated with a `go_package_prefix` override (`buf.gen.yaml`) so they import as `<module>/protocols/...`.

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
- Optional; enabled via `grpc_client.enabled=true` in config.
- Config struct: `config.GRPCClientConfig` (`grpc_client.*` keys), defaults in `config/init.go`.
- Hybrid architecture: pure gRPC client in `pkg/userservice/`, module wrapper in `internal/grpcclient/`.
- Client library: `pkg/userservice/` provides gRPC client interface working with proto types only; no internal/ dependencies.
- Module wrapper: `internal/grpcclient/` implements `module.Module` (Init/Start/Stop/HealthCheck) and `IClient` interface.
- Conversions: `internal/grpcclient/conversions.go` converts proto ↔ `internal/models` domain types at module boundary.
- Registration: infrastructure level (after database, before service); no dependency on service layer.
- HTTP integration: HTTP module receives `grpcclient.IClient` interface; handlers use it to fetch from external services.
- Service independence: service layer handles local business logic only; does NOT depend on grpcClient.
- Health check: simple client initialization check; actual RPC calls use per-request timeouts.
- Graceful shutdown: closes gRPC connection in `Stop()`.
- Error handling: module maps gRPC errors (not found, unavailable) to domain errors; handlers return 503 when client is nil.
- Keep-alive: configurable via `grpc_client.keep_alive.*` for connection health.
- Interface-based: `IClient` interface enables easy mocking in tests; mock implementation in `internal/grpcclient/mock/`.

### Named gRPC Clients
- Config map `grpc_clients.<name>.{address,enabled,timeout,keep_alive.*}` (`config.Scheme.GRPCClients`); empty by default; `enabled` defaults to true once declared.
- Names (`^[a-z][a-z0-9_]*$`) come from config file keys or env `GRPC_CLIENT_NAMES` (comma-separated); `config.RegisterGRPCClientDefaults()` (called in `cmd/root` before Unmarshal) sets per-name defaults so `GRPC_CLIENTS_<NAME>_<KEY>` env overrides work without a file.
- One `grpcclient.NamedModule` per enabled client (`grpc-client-<name>`), registered by `app.registerGRPCClients()` after `grpc_client`.
- Shared dialer: `grpcclient.Dial(cfg, extra...)` / `DialOptions(cfg)` build every outgoing connection (credentials, keep-alive, default call timeout); reuse it for new peers.
- Access: `*grpcclient.Clients` (`Conn(name)`, `Names()`; nil-safe) injected via `SetGRPCClients` into HTTP and gRPC modules; `app.GRPCClients()`.
- Health fails only when the connection is missing or shut down, not when the peer is unreachable.

### gRPC TLS / mTLS
- Shared `config.TLSConfig` (`enabled`, `cert_file`, `key_file`, `ca_file`, `require_client_cert` (server, default true), `server_name` (clients), `reload_interval` (default "30s")) under `grpc.tls`, `grpc_client.tls`, `grpc_clients.<name>.tls`; off (plaintext) by default; defaults via `setTLSDefaults`.
- `pkg/tlsreload`: transport-agnostic `Reloader` (re-reads cert/key/CA on handshake at most once per interval, content-compared, keeps previous material on errors); `ServerConfig(clientAuth, nextProtos...)` uses `GetConfigForClient`, `ClientConfig(serverName)` uses `GetClientCertificate`. TLS 1.2 minimum.
- `internal/tlsconfig`: validates `config.TLSConfig` and builds reloaders (`NewServerReloader`, `NewClientReloader`, `ClientAuth`); validation errors fail Init.
- gRPC server: `serverCredentials` in `internal/grpc/server.go`; clients: `transportCredentials` in `internal/grpcclient/credentials.go` (per-handshake TLS config), used by `DialOptions`.
- Tests generate certs with `pkg/tlsreload/tlstest` into `t.TempDir()`; no fixtures committed.

### gRPC Client Patterns
- Location: hybrid - pure gRPC client in `pkg/<servicename>/`, module wrapper in `internal/grpcclient/`.
- Separation: pkg works with proto types only; module handles proto ↔ domain conversions at boundary.
- Interface: `IClient` interface in `internal/grpcclient/interface.go` for testability; Module implements it.
- Mock: `internal/grpcclient/mock/` provides mock implementation for handler tests.
- Conversions: live in `internal/grpcclient/conversions.go`; convert between proto and `internal/models`.
- HTTP integration: inject `grpcclient.IClient` into HTTP module constructor; pass to handlers needing external data.
- Handler patterns: handlers decide strategy (external only, local only, fallback, aggregate); currently external only with 503 if unavailable.
- Service independence: service layer handles local logic; no external client dependencies.
- Error mapping: module wraps gRPC errors with context; handlers check error strings and map to HTTP status.
- Timeout: use per-request context timeouts from config; keep-alive for connection health.
- Lifecycle: Init establishes connection, Stop closes; Start is no-op; HealthCheck verifies client initialized.
- Testing: use `mock.GRPCClient` for handler tests; test conversions separately; module lifecycle tests verify Init/Start/Stop.

### Adding a New External Service Client
1. Add the proto to the shared protocols repo and pull it (`make proto-update`), then `make generate-proto`.
2. Create client library in `pkg/<servicename>/`: interface (proto types), implementation, unit tests.
3. Create or extend module in `internal/grpcclient/`: add methods + conversions for new service.
4. Add config if new service (or extend existing `GRPCClientConfig` with service-specific settings).
5. Register module in `internal/application.go` at infrastructure level (after database, before service).
6. Inject module into HTTP (or other transport) that needs external data access via `IClient` interface.
7. Update handlers to use new external service methods; handle nil client gracefully (return 503).
8. Add tests: mock for handler tests, conversion tests, module lifecycle tests.
9. Document in README.md with configuration and usage examples.

### HTTP Module
- Optional; enabled via `http.enabled=true` in config.
- Config struct: `config.HTTPConfig` (`http.*` keys), defaults in `config/init.go`.
- Module implementation: `internal/http/` (Init/Start/Stop/HealthCheck).
- Uses go-swagger for spec-first API development (Swagger 2.0 format).
- API spec: `api/swagger.yaml`; generated server code in `internal/http/server/` (gitignored).
- Middleware chain (justinas/alice): StripAuthHeaders → Recovery → Logger → CORS → RateLimit → Handler.
- Auth: token validation via the auth service (`internal/authclient` + `internal/http/auth`, see HTTP Authentication); mock mode for local dev with `http.mock_auth=true`.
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
- Auth service client: `internal/authclient` (`auth-client` module), registered by `app.registerAuthClient()` at the infra stage when `http.auth_service.enabled=true`; dials via `grpcclient.Dial` (`http.auth_service.{address,timeout,tls.*}`); implements `auth.Validator` (`AuthService.ValidateToken`, example contract `api/proto/authservice/auth.proto`; real projects keep it in the protocols repo). Separate module so HTTP and WebSocket share it.
- Transport-neutral primitives in `internal/auth`: `Principal` (user id, email, roles, claims, expiry), `WithPrincipal`/`FromContext`, `ErrUnauthenticated`/`ErrUnavailable`, `CachedValidator` (TTL `cache_ttl` default 5s / `0s` off, LRU `cache_size` default 10000, SHA-256 keys, no negative caching, never past token expiry), gRPC metadata helpers + client interceptors.
- `internal/http/auth`: `Auth.Authenticator` replaces `api.APIKeyAuthenticator` (go-openapi `APIKeyAuthCtx`), so the principal is in `params.HTTPRequest.Context()`; handler principal is `*models.User`. Mapping: unauthenticated/invalid/expired → 401, unavailable/deadline → 503, else 500 (logged). Auth service disabled and not mocked → 401.
- `http.mock_auth=true`: any bearer token → fixed mock user/principal. Admin check: `Auth.IsAdmin(email)` (`http.admin_emails`).
- Propagation: `grpcclient.DialOptions` installs `auth.UnaryClientInterceptor`/`StreamClientInterceptor` → outgoing `x-auth-user-id`, `x-auth-claims-bin` (JSON). Pass the request ctx to outgoing calls.
- Anti-spoofing: `middlewares.StripAuthHeaders` (first in chain) drops inbound `X-Auth-*` headers; the gRPC server strips `x-auth-*` metadata unless `grpc.trust_auth_metadata=true` (and, with `grpc.tls.enabled`, only from peers with a verified client cert).

### HTTP Middleware
- Recovery: catch panics, log stack trace, return 500.
- Logger: log request method, path, duration, status code; Info for 2xx/3xx, Error for 4xx/5xx.
- CORS: configurable origins/methods/headers via `http.cors.*` config; preflight support.
- RateLimit: token bucket per client IP (`net.SplitHostPort(RemoteAddr)`); `X-Forwarded-For` only from `http.rate_limit.trusted_proxies` (right-most untrusted hop); idle limiters evicted after `http.rate_limit.idle_ttl`; health endpoints exempt.
- Chain with justinas/alice: `alice.New(Recovery(), Logger(), CORS(), RateLimit()).Then(handler)`.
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
- Client → Server: `subscribe`, `unsubscribe`, `publish`, `broadcast`, `ping`, `request`, `cancel`; any other type → handler from `RegisterCustomHandler` (else `unknown message type`).
- Server → Client: `connected`, `subscribed`, `unsubscribed`, `message`, `error`, `pong`, `chunk`, `done`.
- Several messages may share one frame, newline-separated (write pump batching).

### WebSocket Stream Requests
- `request` {request_id, method, data} → `chunk`* → exactly one `done` or `error` {request_id}; `cancel` {request_id} → `error` "request canceled".
- Handlers: `MessageHandlers.RegisterStreamHandler` / `Module.RegisterStreamHandler(method, func(ctx, *StreamRequest, SendFunc) error)` in `internal/websocket/streams.go`; one goroutine per request; ctx canceled on cancel/disconnect and carries the principal.
- `SendFunc` JSON-encodes (protojson for proto messages) and applies backpressure: waits up to `write_wait` for buffer space, then closes the slow client; never drops chunks.
- Errors: `*ClientError` shown as is, gRPC status as `<Code>: <message>`, others → `internal server error` (logged); panics recovered.
- Duplicate running `request_id` rejected; `websocket.limits.max_requests_per_client` (default 10) bounds concurrency; `RelayServerStream(recv, send)` relays a gRPC server stream.
- Server.Stop closes clients and waits for handlers (`waitStreams`).

### WebSocket Auth
- `websocket.auth.enabled` (default false): token checked before upgrade via `auth.Validator` (`app.wsAuthValidator()`: `auth.MockValidator` with `http.mock_auth`, else the `auth-client` module; Init fails if neither).
- Token sources: `Authorization: Bearer`, `Sec-WebSocket-Protocol: bearer, <token>` (browsers; server selects `bearer`), `?token=` only with `websocket.auth.allow_query_token`.
- 401 invalid/missing, 503 auth service unavailable, 500 otherwise; principal on `Client.Principal()` / `Client.Context()`.

### WebSocket Configuration
```yaml
websocket:
  enabled: true
  host: "0.0.0.0"
  port: 8081
  max_message_size: 512000  # 500KB
  ping_interval: "54s"
  pong_wait: "60s"
  limits:
    max_connections: 10000
    max_connections_per_room: 1000
    max_requests_per_client: 10
  auth:
    enabled: false
    allow_query_token: false
```

### WebSocket Testing
- Test module lifecycle with `go test ./internal/websocket/...`.
- Integration tests use real WebSocket connections via `gorilla/websocket` client.
- Test pub/sub: connect multiple clients, subscribe to room, verify message delivery.
- Health check: `curl http://localhost:8081/health`.
- Manual testing: `wscat -c ws://localhost:8081/ws`.

### WebSocket Custom Handlers
- Use `RegisterCustomHandler(msgType, handler)`; `HandleMessage` dispatches non-built-in types to it (ctx = connection ctx).
- Prefer stream requests (`RegisterStreamHandler`) for long-running or streaming work.
- Access service layer via `h.service` for business logic in handlers.
- See `docs/WEBSOCKET_GUIDE.md` for detailed patterns.

### Repository Layer with go-pg
- Repository module wraps `*pg.DB` connection and implements `IRepository` interface.
- Located in `internal/repository/`; registered only when `database.enabled=true`.
- Models use go-pg struct tags (`pg:"column"`) and hooks (`BeforeInsert`, `BeforeUpdate`, `AfterSelect`) for UUID generation, status conversion, timestamps.
- Status enums: use dual fields (`Status UserStatus pg:"-"` + `StatusSQL string pg:"status,use_zero"`); hooks convert between enum and string.
- UUID generation: handled in `BeforeInsert` if UUID is nil; ensures every insert has a UUID.
- Timestamps: DB defaults for `created_at`; DB trigger updates `updated_at` on row updates; Go hooks also set `updated_at` for defense in depth.
- Migrations: use `golang-migrate/migrate` via Makefile; migrations in `db/migrations/` dir; create with `make migrate-create NAME=<name>`; run with `make migrate-up`.
- Connection config: `pg.Options` uses `database.host`, `database.port`, `database.user`, `database.password`, `database.name`, pooling via `max_open_conns` and `max_idle_conns`.
- Health check: `SELECT 1` via `db.WithContext(ctx).Exec` in module `HealthCheck`.
- Graceful shutdown: `db.Close()` in module `Stop`; guard nil before closing.
- Query patterns: `db.Model(model).Column("table.*").Where(...).Select()` for reads; `.Returning("*").Insert()` for creates.
- Error handling: wrap with context (`fmt.Errorf("action: %w", err)`); check `pg.ErrNoRows` for not-found.
- UserGetter pattern: enum with `Get(query *orm.Query, model *Model)`; apply `WherePK()` or `Where()`.

### Database Migrations
- Migrations managed by `golang-migrate/migrate` CLI tool; install via `make migrate-install`.
- Migration files live in `db/migrations/` with sequential numbering (`000001`, `000002`, ...).
- Each migration has `.up.sql` (forward) and `.down.sql` (rollback) files.
- Schema uses PostgreSQL ENUM `user_status` ('active', 'deleted'); DB trigger updates `updated_at` column.
- Create migrations with `make migrate-create NAME=<descriptive_name>`; always test down migrations.
- Apply migrations with `make migrate-up`; rollback with `make migrate-down`; check version with `make migrate-version`; recover with `make migrate-force VERSION=<n>`.
- Use `make migrate-drop` (with confirmation) to drop all tables during local development only.
- Never modify applied migrations; create new migrations to fix issues.
- Use `IF EXISTS`/`IF NOT EXISTS` for idempotent migrations safe to re-run.
- Production: run migrations before app startup or as separate deployment job.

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
- Build: `docker build -t microservice-template .`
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

## CI/CD
- Workflows: `.github/workflows/ci.yml` and `.github/workflows/release.yml`.
- CI: lint/test/build on PRs and `main` via `make lint`, `make test`, `make build`.
- Release: reruns lint/test/build, auto-tags incrementally (`v1`, `v2`, …), creates GitHub release on `main`.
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
