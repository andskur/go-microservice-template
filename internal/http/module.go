// Package http implements the HTTP transport module.
package http

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/go-openapi/loads"
	"github.com/go-openapi/runtime"
	"github.com/go-openapi/runtime/middleware"
	"github.com/justinas/alice"
	goredis "github.com/redis/go-redis/v9"

	"microservice-template/config"
	"microservice-template/internal/grpcclient"
	"microservice-template/internal/http/auth"
	"microservice-template/internal/http/handlers"
	"microservice-template/internal/http/middlewares"
	"microservice-template/internal/http/models"
	httpserver "microservice-template/internal/http/server"
	"microservice-template/internal/http/server/operations"
	"microservice-template/internal/reporter"
	"microservice-template/internal/service"
	"microservice-template/pkg/logger"
)

// HealthAliasPath is the unversioned health endpoint, served in addition to
// <basePath>/health from the swagger spec (e.g. /api/v1/health).
const HealthAliasPath = "/health"

// Module implements module.Module interface for the HTTP server.
//
// The go-swagger generated code provides the API (routing, validation,
// handlers); the HTTP server itself is a plain net/http.Server so that the
// application controls listening, shutdown and signal handling.
type Module struct {
	config      *config.HTTPConfig
	service     service.IService
	grpcClient  grpcclient.IClient
	redis       goredis.UniversalClient // optional; nil when redis.enabled=false
	healthCheck handlers.HealthChecker
	reporter    reporter.ErrorReporter
	api         *operations.MicroserviceTemplateAPIAPI
	handler     http.Handler
	auth        *auth.Auth
	rateLimiter *middlewares.RateLimiter
	server      *http.Server
	listener    net.Listener
	failed      chan error
	addr        atomic.Pointer[net.Addr] // set once listening; read concurrently
	serving     atomic.Bool
}

// Option configures optional HTTP module dependencies.
type Option func(*Module)

// WithRedis injects an optional Redis client (nil = Redis not available).
func WithRedis(client goredis.UniversalClient) Option {
	return func(m *Module) {
		m.redis = client
	}
}

// NewModule creates a new HTTP module instance.
// grpcClient may be nil; opts inject further optional dependencies (e.g. WithRedis).
func NewModule(cfg *config.HTTPConfig, svc service.IService, grpcClient grpcclient.IClient, opts ...Option) *Module {
	m := &Module{
		config:     cfg,
		service:    svc,
		grpcClient: grpcClient,
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// SetHealthChecker sets the function used by the health endpoints to report
// the health of the application (typically module.Manager.HealthCheckAll).
// Must be called before Init.
func (m *Module) SetHealthChecker(fn handlers.HealthChecker) {
	m.healthCheck = fn
}

// SetErrorReporter sets the reporter for panics recovered by the Recovery
// middleware (optional; nil = not reported). Must be called before Init.
func (m *Module) SetErrorReporter(rep reporter.ErrorReporter) {
	m.reporter = rep
}

// Name returns the module identifier.
func (m *Module) Name() string {
	return "http"
}

// Init initializes the HTTP module.
func (m *Module) Init(_ context.Context) error {
	logger.Log().Infof("initializing %s module", m.Name())

	// Initialize auth
	m.auth = auth.NewAuth(m.service, m.config.MockAuth, m.config.AdminEmails)

	// Initialize API
	if err := m.initAPI(); err != nil {
		return fmt.Errorf("init API: %w", err)
	}

	// Initialize server
	if err := m.initServer(); err != nil {
		return fmt.Errorf("init server: %w", err)
	}

	logger.Log().Infof("HTTP server configured on %s", m.server.Addr)
	return nil
}

// Start binds the listen address and serves in the background. A bind error
// fails Start; a later serve error is reported through Failed.
func (m *Module) Start(ctx context.Context) error {
	logger.Log().Infof("starting %s module", m.Name())

	if m.server == nil {
		return errors.New("http module not initialized")
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", m.server.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", m.server.Addr, err)
	}
	m.listener = listener
	m.failed = make(chan error, 1)
	addr := listener.Addr()
	m.addr.Store(&addr)
	m.serving.Store(true)

	go func() {
		defer close(m.failed)
		defer m.serving.Store(false)

		logger.Log().Infof("HTTP server listening on %s", listener.Addr())
		if err := m.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.failed <- fmt.Errorf("http server: %w", err)
		}
	}()

	return nil
}

// Failed reports fatal errors of the running server (see module.Failer).
func (m *Module) Failed() <-chan error {
	return m.failed
}

// Addr returns the address the server is listening on (nil before Start).
func (m *Module) Addr() net.Addr {
	if addr := m.addr.Load(); addr != nil {
		return *addr
	}
	return nil
}

// Stop gracefully shuts down the module.
func (m *Module) Stop(ctx context.Context) error {
	logger.Log().Infof("stopping %s module", m.Name())

	if m.server != nil && m.listener != nil {
		if err := m.server.Shutdown(ctx); err != nil {
			return fmt.Errorf("shutdown server: %w", err)
		}
	}

	logger.Log().Info("HTTP module stopped successfully")
	return nil
}

// HealthCheck returns module health status: whether the server is serving.
//
// It deliberately does not check the rate limiter's Redis: with fail_open a
// Redis outage must not take the pods out of rotation, and readiness reflects
// the pod's own state. Redis health is reported by the redis module.
func (m *Module) HealthCheck(_ context.Context) error {
	if !m.serving.Load() {
		return errors.New("http server not serving")
	}
	return nil
}

// initAPI initializes the API and wires handlers.
func (m *Module) initAPI() error {
	// Load swagger spec
	swaggerSpec, err := loads.Analyzed(httpserver.SwaggerJSON, "")
	if err != nil {
		return fmt.Errorf("load swagger spec: %w", err)
	}

	// Create API instance
	api := operations.NewMicroserviceTemplateAPIAPI(swaggerSpec)

	// Configure logger
	api.Logger = logger.Log().Infof

	// Configure auth
	api.JwtAuth = m.auth.CheckAuth
	api.APIAuthorizer = reportingAuthorizer()

	// Register handlers - pass grpcClient for external service access
	api.UsersGetUserByEmailHandler = handlers.NewGetUserByEmail(m.service, m.grpcClient)
	api.HealthGetHealthHandler = handlers.NewHealth(m.healthCheck)

	// TODO: Add more handlers as you expand the API
	// api.UsersCreateUserHandler = handlers.NewCreateUser(m.service)
	// api.UsersUpdateUserHandler = handlers.NewUpdateUser(m.service)
	// api.UsersDeleteUserHandler = handlers.NewDeleteUser(m.service)
	// api.UsersListUsersHandler = handlers.NewListUsers(m.service)

	versionedHealth := path.Join("/", swaggerSpec.BasePath(), "health")

	// Rate limiting: per client IP in the middleware chain (before auth) and
	// per user ID after authentication (authorizer), see rateLimitAuthorizer.
	rateLimiter, err := middlewares.NewRateLimiter(m.config.RateLimit, m.redis,
		middlewares.WithRouteResolver(routeResolver(api.Context())))
	if err != nil {
		return fmt.Errorf("rate limit: %w", err)
	}
	m.rateLimiter = rateLimiter
	if rateLimiter.Enabled() {
		api.APIAuthorizer = rateLimitAuthorizer(api.APIAuthorizer, rateLimiter)
		api.ServeError = serveErrorWithRetryAfter(api.ServeError)
	}

	// Build middleware chain
	m.handler = alice.New(
		middlewares.Recovery(m.reporter, reportedRoute(api.Context())),
		middlewares.Logger(),
		middlewares.Cors(m.config.CORS),
		rateLimiter.Middleware(HealthAliasPath, versionedHealth),
		middlewares.PathAlias(HealthAliasPath, versionedHealth),
	).Then(api.Serve(nil))
	m.api = api

	return nil
}

// unmatchedRoute is the reported route of requests no swagger route matches.
const unmatchedRoute = "unmatched"

// reportedRoute resolves the swagger route template of a request (e.g.
// /api/v1/users/{email}) for error reports, so path parameter values are never
// sent to the error tracker. The unversioned health alias keeps its own path.
func reportedRoute(apiCtx *middleware.Context) func(*http.Request) string {
	return func(r *http.Request) string {
		if r.URL.Path == HealthAliasPath {
			return HealthAliasPath
		}
		if route, ok := apiCtx.LookupRoute(r); ok {
			return route.PathPattern // includes the base path
		}
		return unmatchedRoute
	}
}

// reportingAuthorizer authorizes every authenticated request (same as the
// go-swagger default) and records the principal's ID (never email/name) in
// the error reporting scope, so reported panics carry the user ID.
func reportingAuthorizer() runtime.Authorizer {
	return runtime.AuthorizerFunc(func(r *http.Request, principal interface{}) error {
		if user, ok := principal.(*models.User); ok && user != nil {
			reporter.SetUserID(r.Context(), user.UUID.String())
		}
		return nil
	})
}

// initServer initializes the HTTP server.
func (m *Module) initServer() error {
	if m.config.Host == "" {
		return fmt.Errorf("http host is required")
	}

	if m.config.Port < 0 || m.config.Port > 65535 {
		return fmt.Errorf("http port must be between 0 and 65535 (0 = random free port)")
	}

	timeout, err := time.ParseDuration(m.config.Timeout)
	if err != nil {
		return fmt.Errorf("parse timeout: %w", err)
	}

	m.server = &http.Server{
		Addr:              net.JoinHostPort(m.config.Host, strconv.Itoa(m.config.Port)),
		Handler:           m.handler,
		ReadHeaderTimeout: timeout,
		ReadTimeout:       timeout,
		WriteTimeout:      timeout,
	}

	return nil
}
