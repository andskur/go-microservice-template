# Module Development Guide

## Overview

The module system provides a standard way to add optional components to your microservice. This guide explains how to create and integrate custom modules.

## Module Interface

All modules must implement the `module.Module` interface defined in `internal/module/module.go`:

```go
type Module interface {
    Name() string
    Init(ctx context.Context) error
    Start(ctx context.Context) error
    Stop(ctx context.Context) error
    HealthCheck(ctx context.Context) error
}
```

### Lifecycle Methods

- **`Name()`**: Returns a unique identifier for the module (e.g., "database", "http-server")
- **`Init(ctx)`**: Initializes resources (establish connections, prepare resources). Called during `App.Init()` before any module starts. Should be idempotent.
- **`Start(ctx)`**: Begins module operation (start servers, consumers, background workers). Called during `App.Serve()` after all modules are initialized. Should be non-blocking - use goroutines for long-running operations.
- **`Stop(ctx)`**: Gracefully shuts down the module. Called during `App.Stop()` in reverse registration order. Must handle being called even if Start was never called or failed. Should respect context timeout.
- **`HealthCheck(ctx)`**: Returns current health status. Should be quick (< 2 seconds) and return error if module is unhealthy.

## Creating a Module

### Step 1: Define Module Configuration (when needed)

Only add configuration when the module is configurable. Some modules (like the service layer) may not need a dedicated config; they can be always-on and rely on optional dependencies.

Example with configuration in `config/scheme.go`:

```go
// MyModuleConfig holds settings for MyModule.
type MyModuleConfig struct {
    Enabled bool   `mapstructure:"enabled"`
    Param1  string `mapstructure:"param1"`
    Param2  int    `mapstructure:"param2"`
}

type Scheme struct {
    Env      string          `mapstructure:"env"`
    // ... other configs
    MyModule *MyModuleConfig `mapstructure:"mymodule"`
}
```

Add defaults in `config/init.go` when config exists:

```go
func setDefaults() {
    // ... other defaults
    viper.SetDefault("mymodule.enabled", false)
    viper.SetDefault("mymodule.param1", "default_value")
    viper.SetDefault("mymodule.param2", 100)
}
```

If a module is always on and has no config (like the service module), skip the config struct and defaults, and document its optional dependencies instead.

### Step 2: Implement Module Interface

Create `internal/mymodule/module.go`:

```go
package mymodule

import (
    "context"
    "fmt"
    
    "microservice-template/config"
    "microservice-template/pkg/logger"
)

// Module implements module.Module interface for MyModule.
type Module struct {
    config *config.MyModuleConfig
    // Add your dependencies here
}

// NewModule creates a new MyModule instance.
func NewModule(cfg *config.MyModuleConfig) *Module {
    return &Module{
        config: cfg,
    }
}

// Name returns the module identifier.
func (m *Module) Name() string {
    return "mymodule"
}

// Init initializes the module resources.
func (m *Module) Init(ctx context.Context) error {
    logger.Log().Infof("initializing %s module", m.Name())
    
    // Initialize your resources here (connect, prepare, etc.)
    // Example:
    // if err := m.connect(); err != nil {
    //     return fmt.Errorf("connect: %w", err)
    // }
    
    return nil
}

// Start begins module operation.
func (m *Module) Start(ctx context.Context) error {
    logger.Log().Infof("starting %s module", m.Name())
    
    // Start your background workers, servers, etc.
    // Use goroutines for long-running operations
    // Example:
    // go m.runWorker(ctx)
    
    return nil
}

// Stop gracefully shuts down the module.
func (m *Module) Stop(ctx context.Context) error {
    logger.Log().Infof("stopping %s module", m.Name())
    
    // Cleanup resources, close connections, etc.
    // Respect context timeout for graceful shutdown
    
    return nil
}

// HealthCheck returns module health status.
func (m *Module) HealthCheck(ctx context.Context) error {
    // Check if module is healthy
    // Return nil if healthy, error otherwise
    // Keep this quick (< 2 seconds)
    
    return nil
}
```

### Step 3: Register Module in Application

In `internal/application.go`, add to `registerModules()` in dependency order. Example with optional dependency injection:

```go
func (app *App) registerModules() error {
    // Infrastructure first: repository (enabled only when database is enabled)
    var repoModule *repository.Module
    if app.config.Database != nil && app.config.Database.Enabled {
        repoModule = repository.NewModule(app.config.Database)
        app.modules.Register(repoModule)
    }

    // Business logic: service module always registers; repository is optional
    // Use provider pattern to defer repository retrieval until after Init
    var repoProvider service.RepositoryProvider
    if repoModule != nil {
        repoProvider = repoModule  // Module implements RepositoryProvider interface
    }
    svcModule := service.NewModule(repoProvider)
    app.modules.Register(svcModule)

    // Initialize infrastructure and business logic modules
    ctx := context.Background()
    if repoModule != nil {
        if err := repoModule.Init(ctx); err != nil {
            return fmt.Errorf("init repository module: %w", err)
        }
    }
    if err := svcModule.Init(ctx); err != nil {
        return fmt.Errorf("init service module: %w", err)
    }

    // Capture service instance for transport modules
    app.svc = svcModule.Service()

    // Add transport modules (HTTP, gRPC) after business logic is initialized

    logger.Log().Infof("registered %d modules", app.modules.Count())
    return nil
}
```

Service module guidance:
- Service is always registered.
- Dependencies (repository, cache, events, etc.) use provider pattern when they need to be retrieved after Init.
- Service modules retrieve actual dependencies during their Init() method (after providers have initialized).
- Service methods should handle missing dependencies gracefully (return clear errors).

### Step 4: Handle Module Dependencies

Inject dependencies explicitly via constructors; avoid global lookups. Dependencies may be optional—if so, accept nil and handle gracefully.

**Simple dependency (initialized before dependent):**
```go
// Module B depends on Module A (A is already initialized)
func NewModuleB(cfg *config.ModuleBConfig, moduleA *modulea.Module) *ModuleB {
    return &ModuleB{
        config: cfg,
        depA:   moduleA, // can be nil if optional
    }
}
```

**Provider pattern (for dependencies initialized at same level):**

When a module needs access to another module's resources that are only available after Init, use the provider pattern:

```go
// Define provider interface in dependent module
package service

type RepositoryProvider interface {
    Repository() repository.IRepository
}

// Module accepts provider instead of direct dependency
type Module struct {
    repoProvider RepositoryProvider
    service      IService
}

func NewModule(repoProvider RepositoryProvider) *Module {
    return &Module{
        repoProvider: repoProvider,
    }
}

// Retrieve actual dependency during Init (after provider has initialized)
func (m *Module) Init(ctx context.Context) error {
    var repo repository.IRepository
    if m.repoProvider != nil {
        repo = m.repoProvider.Repository()
    }
    m.service = NewService(repo)
    return nil
}
```

Register in dependency order in `application.go`:

```go
func (app *App) registerModules() error {
    var repoModule *repository.Module

    // 1. Register repository module (infrastructure)
    if app.config.Database != nil && app.config.Database.Enabled {
        repoModule = repository.NewModule(app.config.Database)
        app.modules.Register(repoModule)
    }

    // 2. Register service with repository provider
    var repoProvider service.RepositoryProvider
    if repoModule != nil {
        repoProvider = repoModule  // repoModule implements RepositoryProvider
    }
    svcModule := service.NewModule(repoProvider)
    app.modules.Register(svcModule)

    // 3. Initialize modules in order (provider before dependent)
    ctx := context.Background()
    if repoModule != nil {
        if err := repoModule.Init(ctx); err != nil {
            return fmt.Errorf("init repository: %w", err)
        }
    }
    if err := svcModule.Init(ctx); err != nil {
        return fmt.Errorf("init service: %w", err)
    }

    return nil
}
```

Guidance:
- Use **direct injection** for dependencies that are fully initialized before the dependent module is created.
- Use **provider pattern** when dependencies are initialized at the same level (both are infrastructure or both are business logic).
- Keep constructor injection explicit and typed.
- If a dependency is optional, document the behavior when nil (e.g., service returns `repository not available` errors when DB is disabled).
- Avoid service locators or global registries; pass what you need.
- Always initialize providers before dependents call their methods.

## Best Practices

### 1. Idempotent Init
Make `Init()` safe to call multiple times:

```go
func (m *Module) Init(ctx context.Context) error {
    if m.initialized {
        return nil // Already initialized
    }
```

### 2. Optional Dependencies
- Accept optional dependencies as constructor params (direct injection or provider interface); allow nil.
- Use **provider pattern** when the dependency's resources are only available after Init (e.g., repository from database module).
- Retrieve actual dependencies during Init() by calling provider methods (after providers have been initialized).
- Clearly document and handle behavior when a dependency is missing (return explicit errors, not panics).
- Example: the service module always registers; it uses a RepositoryProvider to retrieve the repository after initialization. When repository is nil (database disabled), service methods return `repository not available` errors.

### 3. Dependency Order
- Register infrastructure before business logic; business logic before transports.
- Stop happens in reverse order automatically (LIFO) via the manager.

### 4. Models & Database Integration

**Model Structure:**
- The repository uses [Bun](https://bun.uptrace.dev) (`github.com/uptrace/bun`) with the native `pgdriver` and `pgdialect`.
- Models live in `internal/models/` with Bun struct tags for database mapping (e.g., `bun:"column_name,pk"`) and an embedded `bun.BaseModel` naming the table.
- Use Bun hooks for lifecycle: `BeforeAppendModel` (switch on `*bun.InsertQuery` / `*bun.UpdateQuery`) and `AfterScanRow`.
- Keep validation in `Validate()`; use hooks for DB-specific conversions.

**Keys and timestamps:**
- Primary keys are UUIDv7 (`uuid.NewV7()` from `github.com/gofrs/uuid`), generated in the insert hook when nil. UUIDv7 is time-ordered, so B-tree inserts stay local.
- Timestamp columns are `timestamptz`; the insert hook sets `CreatedAt`/`UpdatedAt` (UTC) when zero, the update hook refreshes `UpdatedAt`, and the `updated_at` DB trigger stays as defense in depth.
- `nullzero` + `default:current_timestamp` means a zero `time.Time` is sent as `DEFAULT`.

**Status Enums with Database:**
- Use dual fields: `Status UserStatus bun:"-"` (enum, not stored) and `StatusSQL string bun:"status,notnull"` (string, stored).
- Convert in hooks: `BeforeAppendModel` sets `StatusSQL = Status.String()` on insert/update; `AfterScanRow` parses `StatusSQL` back to enum.
- Validation uses enum; database uses string; hooks keep them in sync.

**Example User Model with Bun:**
```go
type User struct {
    bun.BaseModel `bun:"table:users,alias:u"`

    UUID      uuid.UUID  `bun:"uuid,pk,type:uuid"`
    Status    UserStatus `bun:"-"`
    StatusSQL string     `bun:"status,notnull"`
    Email     string     `bun:"email,notnull,unique"`
    Name      string     `bun:"name,notnull"`
    CreatedAt time.Time  `bun:"created_at,notnull,nullzero,default:current_timestamp"`
    UpdatedAt time.Time  `bun:"updated_at,notnull,nullzero,default:current_timestamp"`
}

var (
    _ bun.BeforeAppendModelHook = (*User)(nil)
    _ bun.AfterScanRowHook      = (*User)(nil)
)

func (u *User) BeforeAppendModel(_ context.Context, query bun.Query) error {
    switch query.(type) {
    case *bun.InsertQuery:
        return u.prepareInsert(time.Now().UTC()) // UUIDv7, timestamps, StatusSQL
    case *bun.UpdateQuery:
        return u.prepareUpdate(time.Now().UTC()) // UpdatedAt, StatusSQL
    default:
        return nil
    }
}

func (u *User) AfterScanRow(_ context.Context) error {
    status, err := UserStatusFromString(u.StatusSQL)
    if err != nil {
        return fmt.Errorf("parse user status: %w", err)
    }
    u.Status = status
    return nil
}
```

**Repository Implementation (Bun):**
```go
// internal/repository/postgres.go
func (r *PostgresRepository) CreateUser(user *models.User) error {
    if _, err := r.db.NewInsert().Model(user).Returning("*").Exec(ctx); err != nil {
        return fmt.Errorf("insert user %s into db: %w", user.Email, err)
    }
    return nil
}

func (r *PostgresRepository) UserBy(user *models.User, getter UserGetter) error {
    query := r.db.NewSelect().Model(user)
    if err := getter.Get(query, user); err != nil { // getter works on *bun.SelectQuery
        return fmt.Errorf("parse getter: %w", err)
    }
    if err := query.Scan(ctx); err != nil { // sql.ErrNoRows when nothing matched
        return fmt.Errorf("get user from database by %s: %w", getter.String(), err)
    }
    return nil
}
```

**Key Patterns:**
- Use `Returning("*")` on inserts to populate DB defaults back into the model.
- Apply getters via `WherePK()` or `Where("?TableAlias.? = ?", bun.Ident(col), value)` for flexible queries.
- Map not-found with `errors.Is(err, sql.ErrNoRows)` (done in the service layer).
- `PostgresRepository` holds a `bun.IDB`, so it can run on a `*bun.DB` or inside a `bun.Tx`.
- The module opens `sql.OpenDB(pgdriver.NewConnector(...))`, applies `max_open_conns`/`max_idle_conns`/`conn_max_lifetime` to the `database/sql` pool, health-checks with `SELECT 1` and closes the pool in `Stop`.
- Unit-test SQL without a database: `bun.NewDB(sql.OpenDB(pgdriver.NewConnector()), pgdialect.New())` never dials until a query runs, so `query.String()` renders SQL offline (see `internal/repository/user_getter_test.go`).
- Integration tests run only when `TEST_DATABASE_URL` is set (see `internal/repository/integration_test.go`).

**pgvector (opt-in example, not applied by default):**
- Everything is in `docs/examples/pgvector/`: the migration (`documents` table, HNSW index, `updated_at` trigger), the `Document` model (`pgvector.Vector`, `Validate`, UUIDv7 hook) and copy steps. Nothing is in `db/migrations`, `internal/models` or `go.mod` by default.
- The `vector` extension is created by infra / DB bootstrap with a privileged role; the example migration only checks `pg_extension` and fails with a clear message when it is missing.
- Nearest-neighbor query: `db.NewSelect().Model(&docs).OrderExpr("embedding <=> ?", pgvector.NewVector(q)).Limit(5).Scan(ctx)`.
- docker-compose and CI use `pgvector/pgvector:0.8.1-pg16` (PostgreSQL 16 plus the extension files) so the example can be tried locally.


### 5. Fast Health Checks
- Keep `HealthCheck` under 2s; avoid blocking operations.

### 6. No Global Service Locator
- Do not fetch dependencies from globals; use explicit constructor injection.

### 7. Graceful Shutdown
- `Stop` should be idempotent, respect context deadlines, and clean up all resources.
    
    // Do initialization work
    
    m.initialized = true
    return nil
}
```

### 8. Non-blocking Start
Use goroutines for long-running operations:

```go
func (m *Module) Start(ctx context.Context) error {
    // Start background worker
    go m.runWorker(ctx)
    
    // Return immediately - don't block
    return nil
}
```

### 3. Graceful Stop
Respect context timeout for graceful shutdown:

```go
func (m *Module) Stop(ctx context.Context) error {
    // Signal workers to stop
    close(m.stopChan)
    
    // Wait for workers with timeout
    select {
    case <-m.doneChan:
        logger.Log().Info("module stopped gracefully")
    case <-ctx.Done():
        logger.Log().Warn("module stop timed out")
        return ctx.Err()
    }
    
    return nil
}
```

### 4. Fast HealthCheck
Keep health checks under 2 seconds:

```go
func (m *Module) HealthCheck(ctx context.Context) error {
    ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
    defer cancel()
    
    // Quick health check
    if err := m.ping(ctx); err != nil {
        return fmt.Errorf("unhealthy: %w", err)
    }
    
    return nil
}
```

### 5. Error Wrapping
Use `fmt.Errorf` with `%w` for error context:

```go
func (m *Module) Init(ctx context.Context) error {
    if err := m.connect(); err != nil {
        return fmt.Errorf("failed to connect: %w", err)
    }
    return nil
}
```

### 6. Structured Logging
Log all lifecycle events:

```go
logger.Log().Infof("module %s initialized successfully", m.Name())
logger.Log().Errorf("module %s failed to start: %v", m.Name(), err)
```

## Testing Modules

Create `internal/mymodule/module_test.go`:

```go
package mymodule

import (
    "context"
    "testing"
    
    "microservice-template/config"
)

func TestModule_Lifecycle(t *testing.T) {
    cfg := &config.MyModuleConfig{
        Enabled: true,
        Param1:  "test",
    }
    
    mod := NewModule(cfg)
    ctx := context.Background()
    
    // Test Init
    if err := mod.Init(ctx); err != nil {
        t.Fatalf("Init failed: %v", err)
    }
    
    // Test Start
    if err := mod.Start(ctx); err != nil {
        t.Fatalf("Start failed: %v", err)
    }
    
    // Test HealthCheck
    if err := mod.HealthCheck(ctx); err != nil {
        t.Errorf("HealthCheck failed: %v", err)
    }
    
    // Test Stop
    if err := mod.Stop(ctx); err != nil {
        t.Errorf("Stop failed: %v", err)
    }
}

func TestModule_Name(t *testing.T) {
    mod := NewModule(&config.MyModuleConfig{})
    
    if mod.Name() != "mymodule" {
        t.Errorf("expected name 'mymodule', got '%s'", mod.Name())
    }
}
```

## Module Registration Order

Modules are initialized, started, and stopped in the order they are registered. Plan your registration order based on dependencies:

0. **Health port** (`internal/health`, when enabled) - registered first so it starts first and stops last
0b. **Sentry** (`internal/sentry`, when enabled) - registered right after the health port (`app.registerSentry`) so every later module can use its reporter; it stops after every module but the health port, flushing events reported during shutdown
1. **Infrastructure** (database, cache, queue) - no dependencies
2. **Business Logic** (repositories, services) - depend on infrastructure
3. **Transport** (HTTP, gRPC) - depend on business logic

**Important**: Stop happens in **reverse order** (LIFO) to ensure proper cleanup.

## Kubernetes Probes

The health module (`internal/health`, `health.enabled` / `HEALTH_ENABLED`) serves the kubelet's probes on a plaintext port, `health.port` / `HEALTH_PORT` (default 8081). It's a separate `http.Server` from the HTTP API module, so probes keep working when gRPC and the HTTP API require mTLS. Only the kubelet talks to it: don't list the port in the Service.

| Probe | Path | 200 when | 503 when |
|-------|------|----------|----------|
| liveness | `/health` | the process runs, including the shutdown drain | never (stops answering when the listener closes) |
| readiness | `/ready` | every registered module's `HealthCheck` passes | any module fails, or shutdown has begun |

`/ready` returns each module's status as JSON (`ok`, `failing`, `failing_exempt`) and never the error text; errors are logged at warn level.

### What your HealthCheck means for readiness

Your module's `HealthCheck` decides whether the pod gets traffic. Follow these rules:

- **Check only this pod's own state**: its listener is serving, its own database answers, its consumer is connected. A failing check takes the pod out of the Service until it passes again.
- **Never check upstream services.** If every caller of service B went unready when B is down, one outage would empty several Services at once. The gRPC client module reports healthy unless it's shut down; per-request timeouts and error mapping handle a down peer.
- **Use a context and stay fast.** `/ready` gives all checks 2 seconds together; a check that runs out of time counts as failing.
- **Tolerated dependencies are exempt.** If the pod still serves correctly while a dependency is down (e.g. Redis behind a fail-open rate limiter), implement `health.ReadinessExempter`:

  ```go
  // ReadinessExempt keeps a Redis outage from failing /ready: the rate
  // limiter fails open. The status still shows in the /ready body.
  func (m *Module) ReadinessExempt() bool { return true }
  ```

  Operators can also exempt a module by name without code: `health.readiness_exempt: [redis]` (env `HEALTH_READINESS_EXEMPT=redis`).

### Shutdown order

1. `App.Stop` calls `module.Manager.BeginShutdown()`: `/health` and `/ready` return 503 from here on.
2. If `health.shutdown_delay` is set (e.g. `5s`), the app waits that long with every transport still serving, so the endpoints controller removes the pod before connections are refused.
3. Modules stop in reverse registration order; the health module is registered first, so it stops last.

In a module, `Manager.Stopping()` reports whether shutdown has begun.

### Probe settings

```yaml
spec:
  terminationGracePeriodSeconds: 40   # > shutdown_delay + 30s (modules get their own 30s to stop after the delay)
  containers:
    - name: app
      env:
        - { name: HEALTH_ENABLED, value: "true" }
        - { name: HEALTH_PORT, value: "8081" }
        - { name: HEALTH_SHUTDOWN_DELAY, value: "5s" }
      ports:
        - { name: health, containerPort: 8081 }   # not in the Service
      startupProbe:
        httpGet: { path: /health, port: health }
        periodSeconds: 2
        failureThreshold: 30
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

- A `timeoutSeconds` of 2 is enough: module checks run concurrently with a 1s budget, and a check that hangs counts as failing (an exempt one still doesn't fail `/ready`).
- Keep `HEALTH_SHUTDOWN_DELAY` at least one readiness `periodSeconds`, so the kubelet sees the 503.
- The WebSocket module defaults to 8082, so it doesn't clash with the health port.

## Error Reporting

Modules and transports that want to report errors depend on `reporter.ErrorReporter` (`internal/reporter`), never on the Sentry SDK:

```go
type ErrorReporter interface {
    CaptureException(ctx context.Context, err error)
    Recover(ctx context.Context, recovered any)
}
```

- Accept it as an optional dependency (constructor or `SetErrorReporter` before `Init`) and wrap it with `reporter.OrNop(rep)` so a nil reporter (Sentry disabled) needs no checks.
- Per-request data: `reporter.WithScope(ctx)` creates a mutable scope (the HTTP/gRPC recovery handlers do this); inner layers add `reporter.SetTag(ctx, k, v)` / `reporter.SetUserID(ctx, id)`. Send only opaque IDs, never emails, names, tokens or request bodies.
- Error messages are sent as they are. Never build errors (or panic strings) from user input: `fmt.Errorf("place %s not found", place)` sends the place to Sentry; use IDs or sentinel errors instead (`fmt.Errorf("lookup %s: %w", requestID, ErrPlaceNotFound)`). Panic values other than `error`/`string` are reported by type only.
- HTTP reports tag `http.path` with the matched swagger route template (`/api/v1/users/{id}`), never the raw path. Prefer opaque IDs in path parameters anyway: the access log and other tools may still see the raw path.
- Redaction hook: when a message cannot be kept clean, pass `sentrymod.WithEventFilter(fn)` to `sentrymod.NewModule` in `registerSentry` (`internal/application.go`). Filters run after the built-in scrubber, for errors and transactions, in order; return the (modified) event, or `nil` to drop it. The `hint.OriginalException` lets a filter match on sentinel errors with `errors.Is`.
- The Sentry module's `HealthCheck` only checks that its client is initialized and never calls the Sentry API, so a Sentry outage never fails `/ready`.
- Return errors as usual: the module manager already reports runtime failures (`module.Failer`), `Start`/`Stop` errors, and `App.Init` reports initialization errors.
- Tests: use `reportertest.Recorder` to assert what was reported.

## Example: Database Module

See the following structure for a complete database module example:

```
internal/
├── database/
│   ├── module.go          # Implements module.Module
│   ├── postgres.go        # PostgreSQL-specific code
│   └── repository/        # Repository interfaces
│       └── user.go
├── models/                # Domain models
│   └── user.go
└── repository/            # Repository implementations
    └── postgres/
        └── user.go
```

## Redis Module Pattern

`internal/redis/` is a small infrastructure module that shows how to share a client with other modules:

- `app.registerRedis()` registers and initializes it before the service module and returns its client
  (`redis.UniversalClient`), or `nil` when `redis.enabled=false`.
- The client is passed by constructor options: `service.NewModule(repo, service.WithRedis(client))` and
  `httpmod.NewModule(cfg, svc, grpcClient, httpmod.WithRedis(client))`. Options keep existing call sites unchanged when
  more optional dependencies are added.
- Consumers must treat a `nil` client as "Redis not available" and degrade gracefully.
- Example consumer: the HTTP rate limiter (`http.rate_limit.backend: redis`) validates in `Init` that the client is
  present. It does not add Redis to the HTTP module's `HealthCheck`: consumers that degrade gracefully (fail open)
  must not turn a Redis outage into an unhealthy pod.
- `Init` PINGs Redis; if it fails, startup fails when `redis.require_on_start=true` (default), otherwise it logs a warning
  and go-redis reconnects lazily. `Stop` closes the pool, is idempotent and safe to run concurrently with health checks.
- Readiness reflects the pod's own state, never upstream health: `HealthCheck` fails only before `Init` or after `Stop`
  and never contacts Redis, so a Redis outage does not take every pod out of rotation. `Ping(ctx)` checks reachability
  for diagnostics (2s when the caller sets no deadline).
- `ContextTimeoutEnabled` is on, so a caller's context deadline bounds each command even when the server stops replying.
- Tests use [miniredis](https://github.com/alicebob/miniredis) (in-process, no Docker), including TLS via
  `miniredis.RunTLS` with an `httptest` certificate, and a silent TCP listener for the deadline test.

## gRPC Module Patterns

- Module path: `internal/grpc/` (implements `module.Module`).
- Configuration: `config.GRPCConfig` (`grpc.*` keys) with defaults in `config/init.go`.
- Registration: optional, enabled when `grpc.enabled=true` in config; wired in `internal/application.go` after service module.
- Health: standard `grpc.health.v1` service registered in `Server.RegisterHealthService()`.
- Middleware: logging and recovery interceptors (no Sentry).
- Handler registration: add your handlers in `module.go -> registerHandlers()` (currently empty; populate after generating protos).
- Conversions: add proto helpers under `internal/grpc/` (keeps models package free of proto deps).
- Protocols: the bundled example API lives in `api/proto/`; shared protocols are pulled into `protocols/` via subtree (`make proto-setup PROTO_REPO=...`) and imported as `<module>/protocols/...`.

### Adding a New gRPC Service
1. Pull/update protocols: `make proto-setup` / `make proto-update` (subtree from protocols-template).
2. Generate code: `make generate-proto` (or `make proto-generate PROTO_PACKAGE=<service>` for one package).
3. Add conversion helpers in `internal/grpc/` for your types and enums.
4. Implement handlers in `internal/grpc/` using `service.IService` (or other deps); return gRPC status errors.
5. Register handlers in `module.go -> registerHandlers()`.
6. Keep HealthCheck fast (<2s); server already registers standard health service.

## HTTP Module Patterns

The HTTP module provides a REST API using go-swagger for spec-first development with Swagger 2.0.

- Module path: `internal/http/` (implements `module.Module`).
- Configuration: `config.HTTPConfig` (`http.*` keys) with defaults in `config/init.go`.
- Registration: optional, enabled when `http.enabled=true` in config; wired in `internal/application.go` after service module.
- API Specification: `api/swagger.yaml` (Swagger 2.0 format); server code generated to `internal/http/server/` (gitignored).
- Handlers: implemented in `internal/http/handlers/` as structs with dependencies and `Handle()` method.
- Formatters: `internal/http/formatter/` converts domain models ↔ API models (generated from swagger).
- Middleware: Recovery → Logger → CORS → RateLimit chain using `justinas/alice`.
- Authentication: JWT validation in `internal/http/auth/auth.go`; mock mode for development with `http.mock_auth=true`.
- Health endpoint: `GET /health` checks all module health; returns 200 OK with status JSON.

### Swagger Workflow

```bash
# Install go-swagger (one-time)
make tools   # installs the pinned swagger/buf/protoc plugins into ./bin

# Edit api/swagger.yaml to define your endpoints

# Validate specification
make swagger-validate

# Generate server code (creates internal/http/server/ and internal/http/models/)
make generate-api

# Clean generated code
make swagger-clean
```

**Important**: Use Swagger 2.0 format (not OpenAPI 3.0); go-swagger doesn't support OpenAPI 3.0 yet.

### Adding a New HTTP Endpoint

**Step 1: Define endpoint in `api/swagger.yaml`**

```yaml
paths:
  /widgets/{id}:
    get:
      summary: Get widget by ID
      operationId: getWidget
      parameters:
        - name: id
          in: path
          required: true
          type: string
          format: uuid
      responses:
        200:
          description: Widget found
          schema:
            $ref: '#/definitions/Widget'
        404:
          description: Widget not found
          schema:
            $ref: '#/definitions/Error'
      security:
        - Bearer: []

definitions:
  Widget:
    type: object
    required:
      - id
      - name
    properties:
      id:
        type: string
        format: uuid
      name:
        type: string
      status:
        type: string
        enum: [active, inactive]
```

**Step 2: Generate server code**

```bash
make generate-api
```

**Step 3: Create handler in `internal/http/handlers/widgets.go`**

```go
package handlers

import (
    "errors"
    "net/http"

    "github.com/go-openapi/runtime"
    "github.com/gofrs/uuid"
    "github.com/sirupsen/logrus"

    "microservice-template/internal/http/formatter"
    "microservice-template/internal/http/models"
    "microservice-template/internal/service"
)

// GetWidgetHandler handles GET /widgets/{id} requests.
type GetWidgetHandler struct {
    service service.IService
    log     *logrus.Logger
}

// NewGetWidgetHandler creates a new GetWidgetHandler.
func NewGetWidgetHandler(svc service.IService, log *logrus.Logger) *GetWidgetHandler {
    return &GetWidgetHandler{
        service: svc,
        log:     log,
    }
}

// Handle processes the request.
func (h *GetWidgetHandler) Handle(w http.ResponseWriter, r *http.Request) {
    // Extract path parameter
    vars := mux.Vars(r)
    idStr := vars["id"]
    
    // Parse UUID
    id, err := uuid.FromString(idStr)
    if err != nil {
        DefaultError(w, http.StatusBadRequest, "Invalid ID format")
        return
    }
    
    // Call service
    widget, err := h.service.GetWidgetByID(r.Context(), id)
    if err != nil {
        // Map service errors to HTTP status codes
        if errors.Is(err, service.ErrNotFound) {
            DefaultError(w, http.StatusNotFound, "Widget not found")
            return
        }
        if errors.Is(err, service.ErrRepositoryUnavailable) {
            DefaultError(w, http.StatusServiceUnavailable, "Service temporarily unavailable")
            return
        }
        h.log.Errorf("get widget by id: %v", err)
        DefaultError(w, http.StatusInternalServerError, "Internal server error")
        return
    }
    
    // Convert domain model to API model
    apiWidget := formatter.WidgetToAPI(widget)
    
    // Return success response
    w.Header().Set("Content-Type", "application/json")
    w.WriteHeader(http.StatusOK)
    if err := json.NewEncoder(w).Encode(apiWidget); err != nil {
        h.log.Errorf("encode response: %v", err)
    }
}
```

**Step 4: Create formatter in `internal/http/formatter/widget.go`**

```go
package formatter

import (
    domainModels "microservice-template/internal/models"
    apiModels "microservice-template/internal/http/models"
)

// WidgetToAPI converts domain Widget to API Widget.
func WidgetToAPI(widget *domainModels.Widget) *apiModels.Widget {
    if widget == nil {
        return nil
    }
    
    return &apiModels.Widget{
        ID:     widget.ID.String(),
        Name:   widget.Name,
        Status: widget.Status.String(),
    }
}

// WidgetFromAPI converts API Widget to domain Widget.
func WidgetFromAPI(apiWidget *apiModels.Widget) (*domainModels.Widget, error) {
    if apiWidget == nil {
        return nil, nil
    }
    
    id, err := uuid.FromString(apiWidget.ID)
    if err != nil {
        return nil, fmt.Errorf("parse id: %w", err)
    }
    
    status, err := domainModels.WidgetStatusFromString(apiWidget.Status)
    if err != nil {
        return nil, fmt.Errorf("parse status: %w", err)
    }
    
    return &domainModels.Widget{
        ID:     id,
        Name:   apiWidget.Name,
        Status: status,
    }, nil
}
```

**Step 5: Register handler in `internal/http/module.go`**

```go
func (m *Module) setupRoutes() http.Handler {
    // ... existing middleware setup ...
    
    // Create handlers
    getUserHandler := handlers.NewGetUserHandler(m.service, m.log)
    getWidgetHandler := handlers.NewGetWidgetHandler(m.service, m.log)
    healthHandler := handlers.NewHealthHandler(m.manager, m.log)
    
    // Setup router
    router := mux.NewRouter()
    
    // Public routes
    router.HandleFunc("/health", healthHandler.Handle).Methods(http.MethodGet)
    
    // Protected routes (require JWT)
    protected := router.PathPrefix("").Subrouter()
    protected.Use(m.auth.Authenticate)
    protected.HandleFunc("/users", getUserHandler.Handle).Methods(http.MethodGet)
    protected.HandleFunc("/widgets/{id}", getWidgetHandler.Handle).Methods(http.MethodGet)
    
    // Apply middleware chain
    return m.middleware.Then(router)
}
```

**Step 6: Test the handler in `internal/http/handlers/widgets_test.go`**

```go
package handlers

import (
    "context"
    "net/http"
    "net/http/httptest"
    "testing"

    "github.com/gofrs/uuid"
    "github.com/gorilla/mux"

    "microservice-template/internal/models"
    "microservice-template/internal/service"
    "microservice-template/pkg/logger"
)

func TestGetWidgetHandler_Success(t *testing.T) {
    widgetID := uuid.Must(uuid.NewV4())
    
    mockSvc := &MockService{
        GetWidgetByIDFunc: func(ctx context.Context, id uuid.UUID) (*models.Widget, error) {
            return &models.Widget{
                ID:     widgetID,
                Name:   "Test Widget",
                Status: models.WidgetActive,
            }, nil
        },
    }
    
    handler := NewGetWidgetHandler(mockSvc, logger.Log())
    
    req := httptest.NewRequest(http.MethodGet, "/widgets/"+widgetID.String(), nil)
    req = mux.SetURLVars(req, map[string]string{"id": widgetID.String()})
    w := httptest.NewRecorder()
    
    handler.Handle(w, req)
    
    if w.Code != http.StatusOK {
        t.Errorf("expected status 200, got %d", w.Code)
    }
}

func TestGetWidgetHandler_NotFound(t *testing.T) {
    mockSvc := &MockService{
        GetWidgetByIDFunc: func(ctx context.Context, id uuid.UUID) (*models.Widget, error) {
            return nil, service.ErrNotFound
        },
    }
    
    handler := NewGetWidgetHandler(mockSvc, logger.Log())
    
    req := httptest.NewRequest(http.MethodGet, "/widgets/"+uuid.Must(uuid.NewV4()).String(), nil)
    w := httptest.NewRecorder()
    
    handler.Handle(w, req)
    
    if w.Code != http.StatusNotFound {
        t.Errorf("expected status 404, got %d", w.Code)
    }
}
```

### HTTP Error Mapping Pattern

Map service errors to HTTP status codes consistently:

```go
// Service error → HTTP status mapping
if err != nil {
    switch {
    case errors.Is(err, service.ErrNotFound):
        DefaultError(w, http.StatusNotFound, "Resource not found")
    case errors.Is(err, service.ErrInvalidInput):
        DefaultError(w, http.StatusBadRequest, "Invalid input")
    case errors.Is(err, service.ErrRepositoryUnavailable):
        DefaultError(w, http.StatusServiceUnavailable, "Service temporarily unavailable")
    default:
        h.log.Errorf("unexpected error: %v", err)
        DefaultError(w, http.StatusInternalServerError, "Internal server error")
    }
    return
}
```

### HTTP Authentication Pattern

**Production JWT validation:**
```go
// internal/http/auth/auth.go implements JWT validation
// Protected routes get user context from auth middleware
userID := auth.GetUserID(r)
email := auth.GetEmail(r)
isAdmin := auth.IsAdmin(r)
```

**Development mock mode:**
```bash
# Bypass JWT validation for local testing
export HTTP_MOCK_AUTH=true
curl -H "Authorization: Bearer any-token" http://localhost:8080/users
```

**Auth service integration:**
See detailed TODO in `internal/http/auth/auth.go` for external auth service integration steps.

### HTTP Testing Patterns

**Mock service for handler tests:**
```go
type MockService struct {
    GetWidgetByIDFunc func(ctx context.Context, id uuid.UUID) (*models.Widget, error)
}

func (m *MockService) GetWidgetByID(ctx context.Context, id uuid.UUID) (*models.Widget, error) {
    if m.GetWidgetByIDFunc != nil {
        return m.GetWidgetByIDFunc(ctx, id)
    }
    return nil, errors.New("not implemented")
}
```

**Table-driven handler tests:**
```go
func TestGetWidgetHandler(t *testing.T) {
    tests := []struct {
        name           string
        widgetID       string
        mockFunc       func(ctx context.Context, id uuid.UUID) (*models.Widget, error)
        expectedStatus int
    }{
        {
            name:     "success",
            widgetID: uuid.Must(uuid.NewV4()).String(),
            mockFunc: func(ctx context.Context, id uuid.UUID) (*models.Widget, error) {
                return &models.Widget{ID: id, Name: "Test"}, nil
            },
            expectedStatus: http.StatusOK,
        },
        {
            name:     "not found",
            widgetID: uuid.Must(uuid.NewV4()).String(),
            mockFunc: func(ctx context.Context, id uuid.UUID) (*models.Widget, error) {
                return nil, service.ErrNotFound
            },
            expectedStatus: http.StatusNotFound,
        },
        {
            name:           "invalid uuid",
            widgetID:       "not-a-uuid",
            expectedStatus: http.StatusBadRequest,
        },
    }
    
    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            // ... test implementation
        })
    }
}
```

## gRPC Client Module Pattern

The gRPC client module lets HTTP handlers, services or other transports call any number of peer gRPC services. Each peer is a **named client** configured under `grpc_clients.<name>` and becomes its own module `grpc-client:<name>` (one connection, its own lifecycle and health check). Callers fetch a typed client by name. For a domain-level API, a reusable client library in `pkg/` (proto types only) is wrapped in `internal/grpcclient/` (conversions).

### Architecture

```
config/grpc_clients.go       # RegisterGRPCClients (env/file discovery), Scheme.EnabledGRPCClients

internal/grpcclient/
├── module.go                # Module: one named connection (Init/Start/Stop/HealthCheck, Conn)
├── clients.go               # Clients (set of named modules) + generic Client[T] lookup
├── users.go                 # UserClient: example domain client on the "users" connection
├── interface.go             # IClient (domain methods of the user client) for mocking
├── conversions.go           # Proto ↔ internal/models
├── *_test.go                # Lifecycle, lookup, conversions, calls against a local server
└── mock/
    └── mock.go              # mock.GRPCClient implements IClient for handler tests

pkg/userservice/             # Pure gRPC client (proto only); NewFromConn uses a shared connection

internal/http/
├── module.go                # Receives grpcclient.IClient in constructor
└── handlers/
    └── users.go             # Uses it for external data
```

### Key Principles

1. **One module per peer**: each named client has its own connection, Init/Stop and health check (`grpc-client:<name>` in `/health`)
2. **Typed lookup by name**: `grpcclient.Client(clients, name, pb.NewXClient)` returns the generated stub type; unknown names fail with `ErrClientNotConfigured` at wiring time
3. **Clean separation**: pkg has NO internal/ dependencies; works only with proto types
4. **Module boundary**: conversions happen in internal/grpcclient; domain clients expose domain types
5. **Interface-based**: transports depend on interfaces (generated stubs or IClient), never on `*grpcclient.Module`
6. **Service independence**: the example service layer has NO external client dependencies (inject a stub when a service needs one)
7. **Handler flexibility**: handlers choose strategy (external, local, both)

### Configuration

```yaml
grpc_clients:
  waitlist:
    address: "waitlist:9090"     # required; declaring it switches the client on
  oracle:
    address: "oracle:9090"
    timeout: "10s"               # default deadline for unary calls without one (default 30s)
    keep_alive:
      time: "10s"
      timeout: "1s"
      permit_without_stream: true
  notifications:
    address: "notifications:9090"
    enabled: false               # declared but off
```

The same from env: `GRPC_CLIENTS_<NAME>_<FIELD>`, e.g. `GRPC_CLIENTS_WAITLIST_ADDRESS`, `GRPC_CLIENTS_ORACLE_TIMEOUT`, `GRPC_CLIENTS_ORACLE_KEEP_ALIVE_TIME`, `GRPC_CLIENTS_NOTIFICATIONS_ENABLED`. Env overrides the file per field.

How it works: viper only resolves env vars for keys it knows, and client names are map keys it cannot know in advance. `config.RegisterGRPCClients(os.Environ())` (called in `cmd/root` before `Unmarshal`) collects names from the file and from `GRPC_CLIENTS_*` env vars, and sets the per-client defaults for each name; `AutomaticEnv` then does the rest. Names must match `^[a-z][a-z0-9_]*$` and must not end in `_keep_alive` or `_tls` (ambiguous in env). An unknown field is a startup error (typo guard), both for a `GRPC_CLIENTS_*` var and for a key under `grpc_clients.<name>` in the config file; this includes the `tls.*` block. Only `grpc_clients` (and `grpc.tls` file keys) is checked this strictly. `Scheme.EnabledGRPCClients()` returns the enabled clients and checks that each has an address.

Deprecated: the single `grpc_client.*` block still works; when enabled it is registered as the client `users` (`grpcclient.UsersClientName`) unless `grpc_clients.users` exists, and a deprecation warning is logged only when it is actually used. Its module name, and health check key, changes from `grpc-client` to `grpc-client:users`.

`Clients` is immutable after `NewClients` and safe for concurrent use; each `Module` guards its connection with its own lock.

TLS/mTLS: each client has its own `tls` block (`grpc_clients.<name>.tls.*`, plaintext by default); see [GRPC_GUIDE.md](./GRPC_GUIDE.md#tls-and-mtls).

### Implementation Steps

**Step 1: Define Protocol**

```protobuf
// api/proto/userservice/user.proto
syntax = "proto3";
package userservice;

option go_package = "microservice-template/api/proto/userservice";

service UserService {
  rpc GetUserByEmail(EmailRequest) returns (User);
  rpc GetUserByUUID(UUIDRequest) returns (User);
  rpc CreateUser(CreateUserRequest) returns (User);
}

message User {
  bytes uuid = 1;
  string email = 2;
  string name = 3;
  UserStatus status = 4;
  int64 created_at = 5;
  int64 updated_at = 6;
}

enum UserStatus {
  USER_STATUS_UNSPECIFIED = 0;
  USER_STATUS_ACTIVE = 1;
  USER_STATUS_DELETED = 2;
}

message EmailRequest {
  string email = 1;
}

message UUIDRequest {
  bytes uuid = 1;
}

message CreateUserRequest {
  string email = 1;
  string name = 2;
  UserStatus status = 3;
}
```

Generate: `make generate-proto`

**Step 2: Add the client to config**

Nothing to code: set `GRPC_CLIENTS_USERS_ADDRESS=user-service:9090` (or `grpc_clients.users.address` in the config file). `registerGRPCClients` in `internal/application.go` creates, registers and initializes one `grpcclient.Module` per enabled client.

**Step 3: Fetch a typed client by name**

For a generated stub, no extra code is needed:

```go
// internal/application.go, after the client modules are initialized
waitlist, err := grpcclient.Client(app.grpcClients, "waitlist", waitlistv1.NewWaitlistServiceClient)
if err != nil {
    // ErrClientNotConfigured: not configured (treat as optional, or fail)
    // ErrNotInitialized: fetched before Init
    return fmt.Errorf("waitlist client: %w", err)
}
// waitlist is a waitlistv1.WaitlistServiceClient: pass it to the HTTP module, a service, ...
```

Keep client names in constants next to the wiring (e.g. `const waitlistClient = "waitlist"`) so a typo is one place. The connection caps every unary call at the client's `timeout` (an earlier deadline on ctx is kept); streams are not limited.

**Step 4 (optional): Domain client with conversions**

When transports should see domain types instead of proto types, wrap the stub. The bundled example is `UserClient`, built on the pure client in `pkg/userservice/` over the named connection:

```go
// internal/grpcclient/users.go
const UsersClientName = config.LegacyGRPCClientName // "users"

type UserClient struct {
    client userservice.IUserServiceClient
}

// NewUserClient has the shape grpcclient.Client expects.
func NewUserClient(conn grpc.ClientConnInterface) *UserClient {
    return &UserClient{client: userservice.NewFromConn(conn, 0)} // timeout from the connection
}

func (c *UserClient) GetUserByEmail(ctx context.Context, email string) (*models.User, error) {
    pbUser, err := c.client.UserByEmail(ctx, email)
    if err != nil {
        return nil, mapError(err)
    }
    return UserFromProto(pbUser) // conversion at the boundary
}
```

```go
// internal/grpcclient/interface.go: domain methods only, for mocking
type IClient interface {
    GetUserByEmail(ctx context.Context, email string) (*models.User, error)
    GetUserByUUID(ctx context.Context, userUUID uuid.UUID) (*models.User, error)
    CreateUser(ctx context.Context, user *models.User) (*models.User, error)
}
```

Conversions live in `internal/grpcclient/conversions.go` (`UserFromProto`, `UserStatusToProto`, ...).

**Step 5: Mock and HTTP module**

```go
// internal/grpcclient/mock/mock.go
type GRPCClient struct {
    GetUserByEmailFunc func(ctx context.Context, email string) (*models.User, error)
    GetUserByUUIDFunc  func(ctx context.Context, userUUID uuid.UUID) (*models.User, error)
    CreateUserFunc     func(ctx context.Context, user *models.User) (*models.User, error)
}

var _ grpcclient.IClient = (*GRPCClient)(nil)
```

Generated stubs are interfaces too (`waitlistv1.WaitlistServiceClient`), so handlers that take a stub are tested with a small fake of that interface.

```go
// internal/http/module.go
func NewModule(cfg *config.HTTPConfig, svc service.IService, grpcClient grpcclient.IClient) *Module {
    return &Module{config: cfg, service: svc, grpcClient: grpcClient}
}

func (m *Module) initAPI() error {
    api.UsersGetUserByEmailHandler = handlers.NewGetUserByEmail(m.service, m.grpcClient)
    return nil
}
```

**Step 6: Update Handler**

```go
// internal/http/handlers/users.go
type GetUserByEmail struct {
    service    service.IService
    grpcClient grpcclient.IClient
}

func NewGetUserByEmail(svc service.IService, grpcClient grpcclient.IClient) *GetUserByEmail {
    return &GetUserByEmail{
        service:    svc,
        grpcClient: grpcClient,
    }
}

func (h *GetUserByEmail) Handle(params users.GetUserByEmailParams, _ *models.User) middleware.Responder {
    email := string(params.Email)
    ctx := context.Background()
    
    // Check if grpcClient is available
    if h.grpcClient == nil {
        return users.NewGetUserByEmailServiceUnavailable().
            WithPayload(DefaultError(http.StatusServiceUnavailable, 
                fmt.Errorf("external user service not available"), nil))
    }
    
    // Fetch from external service
    user, err := h.grpcClient.GetUserByEmail(ctx, email)
    
    // NOTE: Alternative patterns available:
    // - Fetch from local: h.service.GetUserByEmail(ctx, email)
    // - Try external, fallback to local
    // - Aggregate both sources
    
    if err != nil {
        // Map errors to HTTP status codes
        errStr := err.Error()
        if strings.Contains(errStr, "not found") {
            return users.NewGetUserByEmailNotFound().
                WithPayload(DefaultError(http.StatusNotFound, err, nil))
        }
        // ... more error handling
    }
    
    return users.NewGetUserByEmailOK().WithPayload(formatter.UserToAPI(user))
}
```

**Step 7: Register in Application**

```go
// internal/application.go (abridged)
func (app *App) registerModules() error {
    // 1. Infrastructure: Repository (optional)
    // ...

    // 2. Infrastructure: named gRPC clients, one module per client
    if err := app.registerGRPCClients(); err != nil {
        return err
    }

    // 3. Business logic: Service
    // ...

    // Initialize infrastructure first (clients included) so transports can use them
    for _, clientModule := range app.grpcClients.Modules() {
        if err := clientModule.Init(ctx); err != nil {
            return fmt.Errorf("init grpc client %q: %w", clientModule.ClientName(), err)
        }
    }
    // ...

    // 4. Transport: HTTP gets the "users" client if configured. Pass a nil
    // interface, not a typed nil, when it is not.
    if app.config.HTTP != nil && app.config.HTTP.Enabled {
        var usersClient grpcclient.IClient
        if users, err := grpcclient.Client(app.grpcClients, grpcclient.UsersClientName,
            grpcclient.NewUserClient); err == nil {
            usersClient = users
        }
        httpModule := httpmod.NewModule(app.config.HTTP, app.svc, usersClient)
        // register + init ...
    }
    return nil
}

func (app *App) registerGRPCClients() error {
    cfgs, err := app.config.EnabledGRPCClients()
    if err != nil {
        return fmt.Errorf("grpc clients config: %w", err)
    }
    app.grpcClients = grpcclient.NewClients(cfgs)
    for _, clientModule := range app.grpcClients.Modules() { // sorted by name
        app.modules.Register(clientModule)
    }
    return nil
}
```

`App.GRPCClients()` exposes the set for wiring code elsewhere.

**Step 8: Test with Mock**

```go
// internal/http/handlers/users_test.go
import "microservice-template/internal/grpcclient/mock"

func TestGetUserByEmail_Success(t *testing.T) {
    expectedUser := &models.User{
        UUID:  uuid.Must(uuid.NewV4()),
        Email: "test@example.com",
        Name:  "Test User",
    }
    
    grpcClient := &mock.GRPCClient{
        GetUserByEmailFunc: func(ctx context.Context, email string) (*models.User, error) {
            return expectedUser, nil
        },
    }
    
    handler := NewGetUserByEmail(service, grpcClient)
    
    // Test handler...
}
```

### Handler Strategy Patterns

**Pattern 1: External Only (Current)**
```go
if h.grpcClient == nil {
    return 503 Service Unavailable
}
user, err := h.grpcClient.GetUserByEmail(ctx, email)
```

**Pattern 2: Local Only**
```go
user, err := h.service.GetUserByEmail(ctx, email)
```

**Pattern 3: External with Local Fallback**
```go
user, err := h.grpcClient.GetUserByEmail(ctx, email)
if err != nil {
    logger.Log().Warnf("external failed, trying local: %v", err)
    user, err = h.service.GetUserByEmail(ctx, email)
}
```

**Pattern 4: Aggregate Both**
```go
externalUser, _ := h.grpcClient.GetUserByEmail(ctx, email)
localUser, _ := h.service.GetUserByEmail(ctx, email)
user := mergeUserData(externalUser, localUser)
```

### Error Handling

**Domain client maps gRPC errors:**
```go
func mapError(err error) error {
    if strings.Contains(err.Error(), "not found") {
        return fmt.Errorf("user not found: %w", err)
    }
    if strings.Contains(err.Error(), "unavailable") {
        return fmt.Errorf("service unavailable: %w", err)
    }
    return err
}
```

**Handler maps to HTTP status:**
```go
switch {
case strings.Contains(err.Error(), "not found"):
    return 404 Not Found
case strings.Contains(err.Error(), "invalid"):
    return 400 Bad Request
case strings.Contains(err.Error(), "unavailable"):
    return 503 Service Unavailable
default:
    return 500 Internal Server Error
}
```

### Best Practices

1. **Pkg purity**: Keep pkg/ free of internal/ imports
2. **Boundary conversions**: Convert proto ↔ domain at module boundary
3. **Interface-based**: Use IClient interface for testability
4. **Handler flexibility**: Let handlers choose data source strategy
5. **Service independence**: Service has no external dependencies
6. **Graceful degradation**: Return 503 when external service unavailable
7. **Error context**: Wrap errors with operation context
8. **Timeout management**: per-client upper limit for unary calls + keep-alive; set an earlier deadline on ctx when a call needs a shorter one
9. **Health**: a client is unhealthy only when not initialized or shut down, not while the peer is unreachable (one peer down must not take this service out of rotation)
10. **Testing**: Mock interfaces at each layer; lifecycle and lookup tests can dial a local `grpc.NewServer()` on `127.0.0.1:0`

## NATS JetStream Module Pattern

`internal/nats` is an infrastructure module with background workers:

- Registered in `registerNATS` (before the service) and exposed via `app.NATS()` (nil when disabled); inject it
  (or the `nats.Publisher` interface) into services/transports through constructors.
- `Init` connects and creates/updates streams and consumers idempotently; `Start` runs one `Consume` loop per
  worker for handlers registered with `RegisterHandler` (must happen before `Start`).
- `EnsureStream` / `EnsureConsumer` expose the same idempotent setup for streams and consumers built from a
  service's own config (call them after `Init`, consumers before `Start`).
- `HealthCheck` reflects the module's own state (not initialized / connection closed), not a temporary
  reconnect; `Ping(ctx)` checks server reachability separately.
- `Stop` stops consuming, waits for in-flight handlers with a `sync.WaitGroup` bounded by the stop context,
  cancels the handler context if it expires, then drains the connection.
- Tests use an embedded `nats-server` with JetStream (`StoreDir: t.TempDir()`, random port).

See [NATS_GUIDE.md](./NATS_GUIDE.md).

## Troubleshooting

### Module not starting
- Check if module is enabled in config
- Verify module is registered in `application.go`
- Check logs for initialization errors

### Module fails health check
- `curl localhost:8081/ready` (health port) lists each module's status; the log has the error
- Ensure dependencies are available
- Check resource connectivity (database, cache, etc.)
- Verify timeout is sufficient (< 2s)

### Shutdown hangs
- Check if `Stop()` respects context timeout
- Ensure goroutines are properly cleaned up
- Look for blocking operations in `Stop()`

## Additional Resources

- Module interface: `internal/module/module.go`
- Module manager: `internal/module/manager.go`
- Configuration schema: `config/scheme.go`
- Configuration defaults: `config/init.go`
