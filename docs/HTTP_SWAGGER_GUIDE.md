# HTTP/Swagger Module Guide

This guide explains how to use the HTTP REST API module in the microservice template. The module uses go-swagger for spec-first API development with OpenAPI/Swagger 2.0.

## Table of Contents

1. [Overview](#overview)
2. [Quick Start](#quick-start)
3. [Configuration](#configuration)
4. [Swagger Specification](#swagger-specification)
5. [Code Generation](#code-generation)
6. [Handler Implementation](#handler-implementation)
7. [Model Conversions](#model-conversions)
8. [Middleware](#middleware)
9. [Authentication](#authentication)
10. [Testing](#testing)
11. [Common Patterns](#common-patterns)
12. [Production Considerations](#production-considerations)

## Overview

The HTTP module provides:
- **Spec-first development**: Define your API in `api/swagger.yaml`, generate Go server code
- **Standard module lifecycle**: Init → Start → Stop → HealthCheck
- **Middleware chain**: Recovery, logging, CORS, rate limiting, `/health` alias
- **Authentication hook**: Bearer token check via `auth.CheckAuth` with mock mode (real JWT validation is a TODO)
- **Error mapping**: Service errors → HTTP status codes
- **Type-safe conversions**: Domain models ↔ API models

### Architecture

```
┌─────────────────────────────────────────────────┐
│  HTTP Request                                   │
└──────────────────┬──────────────────────────────┘
                   │
         ┌─────────▼─────────┐
         │  Middleware Chain │
         │  - Recovery       │
         │  - Logger         │
         │  - CORS           │
         │  - RateLimit      │
         │  - PathAlias      │
         └─────────┬─────────┘
                   │
         ┌─────────▼─────────┐
         │  Authentication   │
         │  JWT / Mock       │
         └─────────┬─────────┘
                   │
         ┌─────────▼─────────┐
         │  Handler          │
         │  - Validate       │
         │  - Call Service   │
         │  - Format Response│
         └─────────┬─────────┘
                   │
         ┌─────────▼─────────┐
         │  Service Layer    │
         └─────────┬─────────┘
                   │
         ┌─────────▼─────────┐
         │  Repository       │
         └───────────────────┘
```

## Quick Start

### 1. Enable HTTP Module

```bash
export HTTP_ENABLED=true
export HTTP_HOST="0.0.0.0"
export HTTP_PORT=8080
export HTTP_MOCK_AUTH=true  # For local development
```

### 2. Run the Service

```bash
make run
```

### 3. Test Endpoints

```bash
# Health check (no authentication required; also at /api/v1/health)
curl http://localhost:8080/health

# Get user by email (mock mode accepts any Bearer token). The bundled handler
# fetches from the external user service, so it returns 503 unless the
# `users` gRPC client is configured (GRPC_CLIENTS_USERS_ADDRESS=<host:port>).
curl -H "Authorization: Bearer test-token" \
  "http://localhost:8080/api/v1/users?email=test@example.com"
```

## Configuration

### Full Configuration Example

```yaml
http:
  enabled: true
  host: "0.0.0.0"
  port: 8080
  timeout: "30s"
  mock_auth: false
  admin_emails:
    - "admin@example.com"

  cors:
    enabled: true
    allowed_origins:
      - "https://myapp.com"
      - "https://app.myapp.com"
    allowed_methods:
      - "GET"
      - "POST"
      - "PUT"
      - "DELETE"
      - "OPTIONS"
      - "PATCH"
    allowed_headers:
      - "*"
    max_age: 3600

  rate_limit:
    enabled: true
    requests_per_sec: 100.0   # default bucket, per key (IP/session/user)
    burst: 20
    idle_ttl: "5m"            # evict limiters of idle clients
    client_ip_header: ""      # off by default; e.g. "Ali-Cdn-Real-Ip", read only from trusted_proxies
    trusted_proxies:          # direct peers (e.g. the ingress) whose client IP header is honored
      - "10.0.0.0/8"
    trust_forwarded_for: false # opt-in: also walk X-Forwarded-For from trusted peers
                              # (trusted_proxies needs client_ip_header or this, or Init fails)
    backend: memory           # memory (per replica) | redis (shared; needs redis.enabled)
    fail_open: true           # redis errors: allow (true) or 503 (false)
    redis:
      key_prefix: "rl:"
    session:                  # optional second key, limited in addition to the IP
      header: "X-Session-Id"
      cookie: "cc_sid"
    routes:                   # per-route limits; unlisted routes use requests_per_sec/burst
      getUserByEmail:         # matched by swagger operationId (case-insensitive)
        rate: 10
        period: "1m"
        burst: 5
      users_lookup:           # or by method + swagger path template
        match: "GET /users"
        rate: 30
        period: "1m"

  auth_service:            # reserved: not read by any code yet
    address: "localhost:9091"
    timeout: "5s"
```

### Environment Variables

Configuration can be overridden with environment variables (dots become underscores):

```bash
HTTP_ENABLED=true
HTTP_HOST="0.0.0.0"
HTTP_PORT=8080
HTTP_TIMEOUT="30s"
HTTP_MOCK_AUTH=true
HTTP_ADMIN_EMAILS="admin1@example.com,admin2@example.com"

# CORS
HTTP_CORS_ENABLED=true
HTTP_CORS_ALLOWED_ORIGINS="https://myapp.com,https://app.myapp.com"

# Rate limiting
HTTP_RATE_LIMIT_ENABLED=true
HTTP_RATE_LIMIT_REQUESTS_PER_SEC=100.0
HTTP_RATE_LIMIT_BURST=20
HTTP_RATE_LIMIT_IDLE_TTL="5m"
HTTP_RATE_LIMIT_TRUSTED_PROXIES="10.0.0.0/8,192.0.2.10"
HTTP_RATE_LIMIT_CLIENT_IP_HEADER="Ali-Cdn-Real-Ip"
HTTP_RATE_LIMIT_SESSION_HEADER="X-Session-Id"
HTTP_RATE_LIMIT_REDIS_KEY_PREFIX="rl:"
# Per-route keys bind from env only for routes listed in config.RateLimitRoutes()
# (viper binds env vars for known keys only; names are lowercased):
HTTP_RATE_LIMIT_ROUTES_GETUSERBYEMAIL_RATE=10
HTTP_RATE_LIMIT_ROUTES_GETUSERBYEMAIL_PERIOD="1m"

# Auth service (reserved, not used yet)
HTTP_AUTH_SERVICE_ADDRESS="localhost:9091"
HTTP_AUTH_SERVICE_TIMEOUT="5s"
```

### Configuration Options

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `enabled` | bool | false | Enable HTTP module |
| `host` | string | "0.0.0.0" | Host interface to bind |
| `port` | int | 8080 | Port to listen on |
| `timeout` | string | "30s" | Server read/read-header/write timeout |
| `swagger_spec` | string | "./api/swagger.yaml" | Unused: the spec is embedded in the generated code at `make generate-api` time |
| `mock_auth` | bool | false | Use mock authentication |
| `admin_emails` | []string | [] | Admin user emails |
| `cors.enabled` | bool | true | Enable CORS |
| `cors.allowed_origins` | []string | ["*"] | Allowed origins |
| `cors.allowed_methods` | []string | ["GET",...] | Allowed HTTP methods |
| `cors.allowed_headers` | []string | ["*"] | Allowed headers |
| `cors.max_age` | int | 3600 | Preflight cache duration (seconds) |
| `rate_limit.enabled` | bool | false | Enable rate limiting |
| `rate_limit.requests_per_sec` | float64 | 100.0 | Requests per second |
| `rate_limit.burst` | int | 20 | Burst size |
| `rate_limit.idle_ttl` | string | "5m" | Evict per-client limiters idle this long, once their bucket has refilled |
| `rate_limit.trusted_proxies` | []string | [] | Direct peers (IPs/CIDRs) whose client IP header is honored |
| `rate_limit.client_ip_header` | string | "" | Client IP header (e.g. `Ali-Cdn-Real-Ip`), read only from trusted proxies; set it only when the proxy overwrites it |
| `rate_limit.trust_forwarded_for` | bool | false | Opt-in: walk `X-Forwarded-For` from trusted proxies |
| `rate_limit.backend` | string | "memory" | `memory` (per replica) or `redis` (shared across replicas; requires `redis.enabled`) |
| `rate_limit.fail_open` | bool | true | On Redis errors allow the request (`true`) or return 503 (`false`) |
| `rate_limit.redis.key_prefix` | string | "rl:" | Prefix of the Redis limiter keys |
| `rate_limit.session.header` / `.cookie` | string | "" | Optional session id source, limited in addition to the IP |
| `rate_limit.routes.<name>.rate` / `.period` / `.burst` / `.match` | int / string / int / string | - / "1s" / rate / "" | Per-route limit |
| `auth_service.address` | string | "localhost:9091" | Auth service gRPC address (reserved, not used yet) |
| `auth_service.timeout` | string | "5s" | Auth service request timeout (reserved, not used yet) |

Rate limiting is keyed on the client IP (plus the session id, if configured and present, and for authenticated
requests the user ID). The port of the TCP peer is ignored. Health endpoints are exempt.

### Health endpoints

`GET /api/v1/health` (from the spec) and the unversioned alias `GET /health` return 200 when every
registered module's `HealthCheck` passes and 503 (listing the failing modules) otherwise.

## Swagger Specification

### Current Spec Structure

The `api/swagger.yaml` uses Swagger 2.0 format:

```yaml
swagger: "2.0"
info:
  title: Microservice Template API
  version: 1.0.0
basePath: /api/v1/   # every path below is served under /api/v1

paths:
  /users:
    get:
      operationId: getUserByEmail
      parameters:
        - name: email
          in: query
          type: string
          format: email
      responses:
        200:
          schema:
            $ref: "#/definitions/User"
```

### Adding a New Endpoint

**Step 1**: Add to `api/swagger.yaml`

```yaml
paths:
  /users/{id}:
    get:
      summary: Get user by UUID
      operationId: getUserByID
      tags:
        - users
      security:
        - jwt: []
      parameters:
        - name: id
          in: path
          required: true
          type: string
          format: uuid
      responses:
        200:
          description: User found
          schema:
            $ref: "#/definitions/User"
        404:
          description: User not found
          schema:
            $ref: "#/definitions/Error"
```

**Step 2**: Regenerate code

```bash
make generate-api
```

**Step 3**: Implement handler (see [Handler Implementation](#handler-implementation))

**Step 4**: Register handler in `internal/http/module.go` → `initAPI()`

```go
api.UsersGetUserByIDHandler = handlers.NewGetUserByID(m.service)
```

### Defining Models

```yaml
definitions:
  CreateUserRequest:
    type: object
    required:
      - email
      - name
    properties:
      email:
        type: string
        format: email
        description: User email address
      name:
        type: string
        minLength: 1
        maxLength: 255
        description: User full name
      status:
        type: string
        enum:
          - active
          - deleted
        default: active
```

## Code Generation

### Generate API Code

```bash
# Validate swagger spec
make swagger-validate

# Generate server code from spec
make generate-api

# Clean generated code
make swagger-clean
```

### Generated Structure

```
internal/http/
├── models/              # Generated API models (gitignored)
│   ├── error.go
│   ├── health.go
│   └── user.go
└── server/              # Generated server code (gitignored)
    ├── server.go        # Generated server runtime (not used; module.go runs a plain net/http.Server)
    ├── operations/      # Operation params/responders + API type wired in module.go
    │   ├── health/
    │   └── users/
    └── embedded_spec.go # Embedded swagger spec
```

### What to Edit vs Generated

**DO NOT EDIT** (regenerated on `make generate-api`):
- `internal/http/server/**`
- `internal/http/models/**`

**DO EDIT** (your implementation):
- `internal/http/handlers/**` - Handler implementations
- `internal/http/formatter/**` - Model conversions
- `internal/http/auth/**` - Authentication logic
- `internal/http/middlewares/**` - Middleware implementations
- `internal/http/module.go` - Module wiring

## Handler Implementation

### Handler Pattern

Example of a service-backed handler. The shipped `internal/http/handlers/users.go` has the same shape but
takes `(svc, grpcClient)` and currently fetches from the external user service via `grpcclient.IClient`
(503 when the client is nil), mapping errors by message.

```go
package handlers

import (
    "context"
    "net/http"

    "github.com/go-openapi/runtime/middleware"

    "microservice-template/internal/http/formatter"
    "microservice-template/internal/http/models"
    "microservice-template/internal/http/server/operations/users"
    "microservice-template/internal/service"
    "microservice-template/pkg/logger"
)

// NewGetUserByEmail creates new handler
func NewGetUserByEmail(svc service.IService) *GetUserByEmail {
    return &GetUserByEmail{service: svc}
}

// GetUserByEmail handler
type GetUserByEmail struct {
    service service.IService
}

// Handle processes the request
func (h *GetUserByEmail) Handle(
    params users.GetUserByEmailParams,
    principal *models.User,
) middleware.Responder {
    // 1. Extract and validate parameters
    email := string(params.Email)
    if email == "" {
        return users.NewGetUserByEmailBadRequest().
            WithPayload(DefaultError(http.StatusBadRequest, 
                service.ErrInvalidInput, nil))
    }

    // 2. Call service layer
    ctx := context.Background()
    user, err := h.service.GetUserByEmail(ctx, email)
    if err != nil {
        logger.Log().Errorf("get user by email %s: %s", email, err.Error())

        // 3. Map service errors to HTTP status codes
        switch {
        case service.IsInvalidInput(err):
            return users.NewGetUserByEmailBadRequest().
                WithPayload(DefaultError(http.StatusBadRequest, err, nil))
        case service.IsNotFound(err):
            return users.NewGetUserByEmailNotFound().
                WithPayload(DefaultError(http.StatusNotFound, err, nil))
        case service.IsRepositoryUnavailable(err):
            return users.NewGetUserByEmailServiceUnavailable().
                WithPayload(DefaultError(http.StatusServiceUnavailable, err, nil))
        default:
            return users.NewGetUserByEmailInternalServerError().
                WithPayload(DefaultError(http.StatusInternalServerError, err, nil))
        }
    }

    // 4. Convert domain model to API model and return
    return users.NewGetUserByEmailOK().WithPayload(formatter.UserToAPI(user))
}
```

### Error Mapping

Map service errors to HTTP status codes:

```go
// Service errors → HTTP status codes
service.ErrInvalidInput           → 400 Bad Request
service.ErrNotFound               → 404 Not Found
service.ErrUnauthorized           → 401 Unauthorized
service.ErrForbidden              → 403 Forbidden
service.ErrConflict               → 409 Conflict
service.ErrRepositoryUnavailable  → 503 Service Unavailable
Unknown errors                    → 500 Internal Server Error
```

### POST/PUT Handler Example

```go
func (h *CreateUser) Handle(
    params users.CreateUserParams,
    principal *models.User,
) middleware.Responder {
    // Convert API model to domain model
    domainUser, err := formatter.UserFromAPI(params.Body)
    if err != nil {
        return users.NewCreateUserBadRequest().
            WithPayload(DefaultError(http.StatusBadRequest, err, nil))
    }

    // Validate
    if err := domainUser.Validate(); err != nil {
        return users.NewCreateUserBadRequest().
            WithPayload(DefaultError(http.StatusBadRequest, err, nil))
    }

    // Create user
    ctx := context.Background()
    if err := h.service.CreateUser(ctx, domainUser); err != nil {
        // Handle errors...
        return users.NewCreateUserInternalServerError().
            WithPayload(DefaultError(http.StatusInternalServerError, err, nil))
    }

    // Return created user
    return users.NewCreateUserCreated().
        WithPayload(formatter.UserToAPI(domainUser))
}
```

## Model Conversions

### Formatter Pattern

**File**: `internal/http/formatter/user.go`

```go
package formatter

import (
    "github.com/go-openapi/strfmt"
    "github.com/gofrs/uuid"

    apimodels "microservice-template/internal/http/models"
    "microservice-template/internal/models"
)

// UserToAPI converts domain User to API User (nil-safe)
func UserToAPI(user *models.User) *apimodels.User {
    if user == nil {
        return nil
    }
    status := user.Status.String()

    return &apimodels.User{
        UUID:      strfmt.UUID(user.UUID.String()),
        Email:     (*strfmt.Email)(&user.Email),
        Name:      &user.Name,
        Status:    &status,
        CreatedAt: strfmt.DateTime(user.CreatedAt),
        UpdatedAt: strfmt.DateTime(user.UpdatedAt),
    }
}

// UserFromAPI converts API User to domain User; nil fields are skipped and an
// unknown status returns an error.
func UserFromAPI(apiUser *apimodels.User) (*models.User, error) {
    // see internal/http/formatter/user.go for the full implementation
}
```

### Type Conversions

| Domain Type | API Type | Conversion |
|-------------|----------|------------|
| `string` | `strfmt.Email` | `strfmt.Email(str)` / `string(email)` |
| `uuid.UUID` | `strfmt.UUID` | `strfmt.UUID(id.String())` / `uuid.FromString(id.String())` |
| `time.Time` | `strfmt.DateTime` | `strfmt.DateTime(t)` / `time.Time(dt)` |
| `UserStatus` | `string` | `status.String()` / `UserStatusFromString(str)` |

## Middleware

### Middleware Chain

Middleware is applied in order (alice chain):

```go
Recovery() → Logger() → Cors() → RateLimit() → PathAlias("/health" → "/api/v1/health") → go-swagger API
```

Authentication is not a middleware: go-swagger calls `auth.CheckAuth` (wired as `api.JwtAuth`) for
operations that declare `security: - jwt: []`.

### Recovery Middleware

Catches panics and returns 500 errors:

```go
// Automatically logs stack traces
// Returns: {"code":500,"message":"internal server error"}
```

### Logger Middleware

Logs every request (method, request URI, status, duration) at Info level, regardless of status:

```
HTTP GET /api/v1/users?email=test@example.com 200 45.2ms
HTTP POST /api/v1/users 201 123.5ms
HTTP GET /api/v1/users?email=notfound@example.com 404 12.3ms
```

### CORS Middleware

Configure CORS in the config file (see README, "Enabling Modules") or via env vars:

```yaml
http:
  cors:
    enabled: true
    allowed_origins:
      - "https://myapp.com"
    allowed_methods:
      - "GET"
      - "POST"
    allowed_headers:
      - "Authorization"
      - "Content-Type"
    max_age: 3600
```

Answers preflight `OPTIONS` requests with `204 No Content`.

### Rate Limit Middleware

Rate limiter keyed on client IP, optional session id and authenticated user (health endpoints exempt):

```yaml
http:
  rate_limit:
    enabled: true
    requests_per_sec: 100.0  # 100 requests per second
    burst: 20                 # Allow burst of 20
```

Returns `429 Too Many Requests` (from the middleware: `{"code":429,"message":"rate limit exceeded"}`) with
`Retry-After` (whole seconds, rounded up) when the limit is exceeded. Limited responses also carry `X-RateLimit-Limit`
(the burst) and `X-RateLimit-Remaining`.

**Backends.** `memory` (default) keeps a token bucket per key in each replica. `redis` uses the Redis module's
client and a GCRA Lua script (one atomic call per key check, keys expire on their own, prefixed with
`redis.key_prefix`, default `rl:`) so limits hold across replicas. Rates mean the same for both (sustained rate, max
requests at once). `backend: redis` without `redis.enabled: true` fails `Init` with a clear error. Each Redis call is
bounded to 500ms. When Redis errors, `fail_open: true` (default) lets the request through (a warning is logged at
most every 10s) and `fail_open: false` returns `503`. The HTTP module `HealthCheck` does **not** check Redis: a Redis
outage with fail-open must not take pods out of rotation. Redis health is the Redis module's own `HealthCheck`.

**Per-route limits.** `routes.<name>` gives a route its own budget: `rate` requests per `period` (default `1s`), up
to `burst` at once (default `rate`). A route matches by `match` (`"POST /oracle/{id}"`: method plus the path template
as written under `paths:` in swagger.yaml, without the basePath) or, without `match`, by the swagger `operationId`
equal to `<name>` (case-insensitive: viper lowercases keys). Routes without a limit, and unknown paths, share the
default bucket (`requests_per_sec`/`burst`). Viper only binds env vars for keys it knows, so list your operationIds
in `config.RateLimitRoutes()` (or call `config.SetRateLimitRouteDefaults`) to set limits from env alone, e.g.
`HTTP_RATE_LIMIT_ROUTES_CREATESIGNUP_RATE=5` and `HTTP_RATE_LIMIT_ROUTES_CREATESIGNUP_PERIOD=1m`. A registered
route with `rate: 0` uses the default limit.

**Client IP behind a CDN.** The client IP resolver (`internal/http/clientip`, reusable by handlers) uses the TCP
peer, unless the peer is inside `trusted_proxies`; then it reads `client_ip_header` (off by default; the gateway behind
Alibaba Cloud CDN sets `HTTP_RATE_LIMIT_CLIENT_IP_HEADER=Ali-Cdn-Real-Ip`). Set the header only when the trusted proxy
overwrites it: most proxies (ingress-nginx, AWS ALB, plain nginx) pass unknown client headers through, so clients could
pick their own IP and get a new bucket per request. `trusted_proxies` with neither the header nor
`trust_forwarded_for` fails Init. A
header from any other peer is ignored, so clients cannot pick their IP. `X-Forwarded-For` is read only with
`trust_forwarded_for: true` (right-most hop that is not a trusted proxy). In Kubernetes (CDN -> SLB -> ingress -> pod)
the pod's peer is the ingress, so:

- set `trusted_proxies` to the ingress pods' CIDR (the pod network the ingress controller runs in), never `0.0.0.0/0`;
- make the ingress pass `Ali-Cdn-Real-Ip` only for requests from the CDN back-to-origin ranges and strip or overwrite
  it otherwise (e.g. restrict the API ingress to the CDN source ranges, or clear the header for other sources), since
  the pod can only check that the header came through the ingress.

**Keys.** Keys include the route bucket (`<route>` = route name or `default`). These limits apply:

1. **Client IP** (`ip:<route>:<addr>`) in the middleware chain, for every non-health request. It runs before
   authentication, so it also protects against floods of invalid tokens.
2. **Session id** (`sid:<route>:<sha256>`) when `session.header` or `session.cookie` is set and the request carries
   one. It is checked in addition to the IP: a missing or spoofed session id never lifts the IP limit, and rotating
   ids from one IP still hits the IP limit.
3. **User ID** (`user:<route>:<uuid>`) for authenticated requests. go-swagger authenticates inside `api.Serve`, after the
   middleware chain, so this check is an `APIAuthorizer` wrapper (`internal/http/ratelimit.go`): the go-openapi runtime
   calls it right after a successful authentication with the principal, and its errors keep their HTTP code (429/503).
   Public routes (`security: []`, e.g. health) never reach it.

An authenticated request therefore consumes one token from its IP bucket and one from its user bucket. The per-user
429 also carries `Retry-After` (the API's `ServeError` is wrapped to set it).

## Authentication

### Mock Mode (Development)

For local development without the auth service:

```yaml
http:
  mock_auth: true
```

Mock mode returns a test user for any `Authorization` header value. Without mock mode every
request to a protected endpoint is rejected with 401, because real JWT validation is not implemented yet.

Mock user:
- UUID: `fa734dc4-22e6-41c5-a913-30c302c1ca68`
- Email: `test@example.com`
- Name: `Test User`
- Status: `active`

### Auth Service Integration

Not implemented yet: `CheckAuth` in `internal/http/auth/auth.go` has a TODO where token validation
belongs, and the `http.auth_service.*` keys are reserved for it. Suggested steps:
1. Add auth service gRPC client dependency
2. Initialize client in `NewAuth()`
3. Call `ValidateToken()` in `CheckAuth()`
4. Handle errors (invalid, expired, network)
5. Add connection pooling and retry logic
6. Consider token caching for performance

### Admin Role Checking

Configure admin emails:

```yaml
http:
  admin_emails:
    - "admin@example.com"
    - "superadmin@example.com"
```

Check in handlers (inject the `*auth.Auth` into the handler; none of the shipped handlers do this yet):

```go
if !h.auth.IsAdmin(string(*principal.Email)) {
    return users.NewDeleteUserForbidden().
        WithPayload(DefaultError(http.StatusForbidden, 
            service.ErrForbidden, nil))
}
```

### Protected vs Public Endpoints

**Protected** (requires JWT):
```yaml
paths:
  /users:
    get:
      security:
        - jwt: []  # Requires authentication
```

**Public** (no auth):
```yaml
paths:
  /health:
    get:
      security: []  # No authentication required
```

## Testing

### Unit Tests

Test handlers with a mock service and the gRPC client mock (`internal/grpcclient/mock`):

```go
func TestGetUserByEmail_Success(t *testing.T) {
    // Setup mock
    grpcClient := &mock.GRPCClient{
        GetUserByEmailFunc: func(ctx context.Context, email string) (*models.User, error) {
            return &models.User{
                UUID:  uuid.Must(uuid.NewV4()),
                Email: email,
                Name:  "Test User",
            }, nil
        },
    }

    handler := NewGetUserByEmail(&mockService{}, grpcClient)

    // Execute
    params := users.GetUserByEmailParams{
        Email: strfmt.Email("test@example.com"),
    }
    responder := handler.Handle(params, principal)

    // Assert
    okResponse, ok := responder.(*users.GetUserByEmailOK)
    if !ok {
        t.Fatalf("expected success response, got %T", responder)
    }
}
```

### Testing with curl

```bash
# Health check
curl -v http://localhost:8080/health

# Get user (with auth)
curl -v \
  -H "Authorization: Bearer test-token" \
  "http://localhost:8080/api/v1/users?email=test@example.com"

# Test error cases
curl -v \
  -H "Authorization: Bearer test-token" \
  "http://localhost:8080/api/v1/users?email=notfound@example.com"
```

### Run Tests

```bash
# Run all HTTP tests
make test-http

# Run specific package
go test -v ./internal/http/handlers/...

# Run with coverage
go test -coverprofile=coverage.out ./internal/http/...
go tool cover -html=coverage.out
```

## Common Patterns

### Pagination

**Swagger**:
```yaml
parameters:
  - name: offset
    in: query
    type: integer
    default: 0
  - name: limit
    in: query
    type: integer
    default: 20
    maximum: 100
```

**Handler**:
```go
offset := int(params.Offset)
limit := int(params.Limit)
if limit > 100 {
    limit = 100
}

users, total, err := h.service.ListUsers(ctx, offset, limit)
```

### Filtering

```yaml
parameters:
  - name: status
    in: query
    type: string
    enum: [active, deleted]
  - name: created_after
    in: query
    type: string
    format: date-time
```

### Sorting

```yaml
parameters:
  - name: order_by
    in: query
    type: string
    enum: [created_at, updated_at, email]
    default: created_at
  - name: order
    in: query
    type: string
    enum: [asc, desc]
    default: desc
```

### Batch Operations

```yaml
paths:
  /users/batch:
    post:
      operationId: createUsersBatch
      parameters:
        - name: body
          in: body
          schema:
            type: object
            properties:
              users:
                type: array
                items:
                  $ref: "#/definitions/CreateUserRequest"
```

## Production Considerations

### Security

1. **TLS/HTTPS**: Not built in; terminate TLS at a proxy or add it to the `net/http.Server` in `internal/http/module.go`
2. **CORS**: Use specific origins, not `*`
3. **Rate Limiting**: Tune based on expected load
4. **Input Validation**: Validate all inputs in handlers
5. **Secrets**: Never log sensitive data (passwords, tokens)

### Performance

1. **Connection Pooling**: Reuse HTTP client connections
2. **Timeouts**: Set appropriate timeouts for all operations
3. **Caching**: Cache validated JWT tokens
4. **Compression**: Enable gzip for responses
5. **Keep-Alive**: Enable HTTP keep-alive

### Monitoring

1. **Metrics**: Add Prometheus metrics middleware
2. **Tracing**: Add distributed tracing (Jaeger, Zipkin)
3. **Health Checks**: `/health` aggregates every module's `HealthCheck`; make new modules' checks meaningful
4. **Logging**: Use structured logging with request IDs

### Scalability

1. **Horizontal Scaling**: Run multiple instances behind load balancer
2. **Rate Limiting**: Use `http.rate_limit.backend: redis` so limits hold across replicas
3. **Caching**: Use distributed cache (Redis, Memcached)
4. **Database**: Connection pooling and query optimization

### Example Production Config

```yaml
http:
  enabled: true
  host: "0.0.0.0"
  port: 8080
  timeout: "30s"
  mock_auth: false
  admin_emails:
    - "admin@example.com"

  cors:
    enabled: true
    allowed_origins:
      - "https://app.example.com"
      - "https://admin.example.com"
    allowed_methods:
      - "GET"
      - "POST"
      - "PUT"
      - "DELETE"
    allowed_headers:
      - "Authorization"
      - "Content-Type"
      - "X-Request-ID"
    max_age: 3600

  rate_limit:
    enabled: true
    requests_per_sec: 1000.0
    burst: 50

  auth_service:            # reserved, not used yet
    address: "auth-service.internal:9091"
    timeout: "5s"
```

## Troubleshooting

### Common Issues

**Issue**: `make generate-api` fails
```bash
# Solution: Validate spec first
make swagger-validate
```

**Issue**: Handler not found
```bash
# Solution: Ensure handler is registered in initAPI()
api.UsersGetUserByEmailHandler = handlers.NewGetUserByEmail(m.service, m.grpcClient)
```

**Issue**: CORS errors in browser
```bash
# Solution: Check allowed origins and enable CORS
http:
  cors:
    enabled: true
    allowed_origins:
      - "https://yourapp.com"
```

**Issue**: Rate limit too strict
```bash
# Solution: Increase limits or disable for development
http:
  rate_limit:
    enabled: false  # or increase requests_per_sec
```

## Further Reading

- [Swagger 2.0 Specification](https://swagger.io/specification/v2/)
- [go-swagger Documentation](https://goswagger.io/)
- [api/README.md](../api/README.md) - Swagger spec guide
- [MODULE_DEVELOPMENT.md](./MODULE_DEVELOPMENT.md) - Module patterns
