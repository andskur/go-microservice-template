// Package internal contains the core application wiring.
package internal

import (
	"context"
	"fmt"
	"os/signal"
	"syscall"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"microservice-template/config"
	grpcmod "microservice-template/internal/grpc"
	grpcclientmod "microservice-template/internal/grpcclient"
	healthmod "microservice-template/internal/health"
	httpmod "microservice-template/internal/http"
	"microservice-template/internal/metrics"
	"microservice-template/internal/module"
	natsmod "microservice-template/internal/nats"
	redismod "microservice-template/internal/redis"
	"microservice-template/internal/repository"
	"microservice-template/internal/service"
	wsmod "microservice-template/internal/websocket"
	"microservice-template/pkg/logger"
	"microservice-template/pkg/version"
)

// App is the main microservice application instance.
type App struct {
	config  *config.Scheme
	version *version.Version
	modules *module.Manager
	health  *healthmod.Module // nil unless the health port is enabled

	// metrics is nil when metrics are disabled; its accessors are nil-safe.
	metrics *metrics.Module

	// Services (exposed to transports like HTTP/gRPC)
	// Will be nil if dependent modules (e.g., repository) are not enabled.
	svc service.IService

	// nats is the NATS JetStream module; nil when nats.enabled=false.
	nats *natsmod.Module

	// Named gRPC clients to peer services (empty when none is configured).
	grpcClients *grpcclientmod.Clients
}

// NewApplication creates a new App instance.
func NewApplication() (app *App, err error) {
	ver, err := version.NewVersion()
	if err != nil {
		return nil, fmt.Errorf("init app version: %w", err)
	}

	return &App{
		config:  &config.Scheme{},
		version: ver,
		modules: module.NewManager(),
	}, nil
}

// Init initializes the application and all registered modules.
func (app *App) Init() error {
	// Register and initialize modules based on configuration
	// Note: registerModules handles both registration and initialization
	// in the correct order to ensure dependencies are available
	if err := app.registerModules(); err != nil {
		return fmt.Errorf("register modules: %w", err)
	}

	return nil
}

// registerModules registers enabled modules based on configuration.
// Modules are registered in dependency order:
// 1. Infrastructure (database, cache, queue).
// 2. Business logic (repositories, services).
// 3. Transport (http, grpc).
//
//nolint:gocyclo // should decompose later
func (app *App) registerModules() error {
	// 0. Health port (optional): registered first so it starts first and stops
	// last; /ready reports 503 as soon as shutdown begins.
	if err := app.registerHealth(); err != nil {
		return err
	}

	// 0b. Infrastructure: Metrics next, so collectors exist before others init
	if err := app.registerMetrics(); err != nil {
		return err
	}

	// 1. Infrastructure: Repository (database-backed) is optional
	var repoModule *repository.Module
	if app.config.Database != nil && app.config.Database.Enabled {
		logger.Log().Info("database enabled, registering repository module")

		repoModule = repository.NewModule(app.config.Database)
		app.modules.Register(repoModule)
	}

	// 2. Infrastructure: named gRPC clients for peer services (optional),
	// one module (connection + health check) per client.
	if err := app.registerGRPCClients(); err != nil {
		return err
	}

	// Infrastructure: NATS JetStream (optional)
	if err := app.registerNATS(context.Background()); err != nil {
		return err
	}

	// Infrastructure: Redis (optional); client is nil when disabled
	redisClient, err := app.registerRedis()
	if err != nil {
		return err
	}

	// 3. Business logic: Service module is always registered; repository may be nil
	logger.Log().Info("registering service module")

	// Pass repository module as provider; service will retrieve repository during Init
	// (after repository module has been initialized).
	// Explicitly pass nil to avoid typed nil interface gotcha.
	var repoProvider service.RepositoryProvider
	if repoModule != nil {
		repoProvider = repoModule
	}
	svcModule := service.NewModule(repoProvider, service.WithRedis(redisClient))
	app.modules.Register(svcModule)

	// Initialize infrastructure and business logic modules first
	// so we can retrieve the service instance for transport modules
	ctx := context.Background()
	if err := app.initRepository(ctx, repoModule); err != nil {
		return err
	}
	for _, clientModule := range app.grpcClients.Modules() {
		if err := clientModule.Init(ctx); err != nil {
			return fmt.Errorf("init grpc client %q: %w", clientModule.ClientName(), err)
		}
	}
	if err := svcModule.Init(ctx); err != nil {
		return fmt.Errorf("init service module: %w", err)
	}

	// Capture service instance after initialization
	app.svc = svcModule.Service()

	logger.Log().Info("infrastructure modules initialized successfully")

	// 4. Transport: HTTP module (optional) - receives both service AND grpcClient
	if app.config.HTTP != nil && app.config.HTTP.Enabled {
		logger.Log().Info("http enabled, registering http module")

		// The example user handler uses the "users" client when it is configured.
		// Pass a nil interface (not a typed nil) when it is not.
		var usersClient grpcclientmod.IClient
		if users, err := grpcclientmod.Client(app.grpcClients, grpcclientmod.UsersClientName,
			grpcclientmod.NewUserClient); err == nil {
			usersClient = users
		}

		httpModule := httpmod.NewModule(app.config.HTTP, app.svc, usersClient, httpmod.WithRedis(redisClient))
		httpModule.SetHealthChecker(app.modules.HealthCheckAll)
		httpModule.SetMetrics(app.metrics.HTTP())
		app.modules.Register(httpModule)

		// Initialize HTTP module
		if err := httpModule.Init(ctx); err != nil {
			return fmt.Errorf("init http module: %w", err)
		}
	}

	// 5. Transport: gRPC server module (optional)
	if app.config.GRPC != nil && app.config.GRPC.Enabled {
		logger.Log().Info("grpc enabled, registering grpc module")

		grpcModule := grpcmod.NewModule(app.config.GRPC, app.svc)
		grpcModule.SetMetrics(app.metrics.GRPCServer())
		app.modules.Register(grpcModule)

		// Initialize gRPC module
		if err := grpcModule.Init(ctx); err != nil {
			return fmt.Errorf("init grpc module: %w", err)
		}
	}

	// 6. Transport: WebSocket server module (optional)
	if app.config.WebSocket != nil && app.config.WebSocket.Enabled {
		logger.Log().Info("websocket enabled, registering websocket module")

		wsModule := wsmod.NewModule(app.config.WebSocket, app.svc)
		app.modules.Register(wsModule)

		// Initialize WebSocket module
		if err := wsModule.Init(ctx); err != nil {
			return fmt.Errorf("init websocket module: %w", err)
		}
	}

	logger.Log().Infof("registered and initialized %d modules", app.modules.Count())
	return nil
}

// registerRedis registers and initializes the Redis module when enabled and
// returns its client (nil when disabled).
func (app *App) registerRedis() (goredis.UniversalClient, error) {
	if app.config.Redis == nil || !app.config.Redis.Enabled {
		return nil, nil
	}

	logger.Log().Info("redis enabled, registering redis module")

	redisModule := redismod.NewModule(app.config.Redis)
	app.modules.Register(redisModule)

	if err := redisModule.Init(context.Background()); err != nil {
		return nil, fmt.Errorf("init redis module: %w", err)
	}
	return redisModule.Client(), nil
}

// registerNATS registers and initializes the NATS JetStream module when enabled.
// Pass app.nats to services/transports that publish, and register worker
// handlers (app.nats.RegisterHandler) before Serve starts the modules.
func (app *App) registerNATS(ctx context.Context) error {
	if app.config.NATS == nil || !app.config.NATS.Enabled {
		return nil
	}
	logger.Log().Info("nats enabled, registering nats module")

	app.nats = natsmod.NewModule(app.config.NATS)
	app.modules.Register(app.nats)
	if err := app.nats.Init(ctx); err != nil {
		return fmt.Errorf("init nats module: %w", err)
	}
	return nil
}

// registerGRPCClients creates and registers one module per enabled named gRPC
// client (including the deprecated single grpc_client, as "users").
func (app *App) registerGRPCClients() error {
	cfgs, err := app.config.EnabledGRPCClients()
	if err != nil {
		return fmt.Errorf("grpc clients config: %w", err)
	}
	// Warn only when the legacy block is what the "users" client actually uses
	// (it is ignored when grpc_clients.users is declared).
	if legacy := app.config.GRPCClient; legacy != nil && cfgs[grpcclientmod.UsersClientName] == legacy {
		logger.Log().Warnf("grpc_client.* is deprecated; configure grpc_clients.%s.* instead",
			grpcclientmod.UsersClientName)
	}

	app.grpcClients = grpcclientmod.NewClients(cfgs)
	for _, clientModule := range app.grpcClients.Modules() {
		logger.Log().Infof("grpc client %q enabled, registering %s module",
			clientModule.ClientName(), clientModule.Name())
		clientMetrics, err := app.metrics.GRPCClient(clientModule.ClientName())
		if err != nil {
			return err
		}
		clientModule.SetMetrics(clientMetrics)
		app.modules.Register(clientModule)
	}
	return nil
}

// registerHealth registers and initializes the plaintext health port.
func (app *App) registerHealth() error {
	if app.config.Health == nil || !app.config.Health.Enabled {
		return nil
	}
	logger.Log().Info("health enabled, registering health module")

	app.health = healthmod.NewModule(app.config.Health, app.modules)
	app.modules.Register(app.health)
	if err := app.health.Init(context.Background()); err != nil {
		return fmt.Errorf("init health module: %w", err)
	}
	return nil
}

// initRepository initializes the repository module (nil when the database is
// disabled) and registers its connection pool stats. The stats need the
// *sql.DB, which exists only after Init; the label is a fixed name, never the DSN.
func (app *App) initRepository(ctx context.Context, repoModule *repository.Module) error {
	if repoModule == nil {
		return nil
	}
	if err := repoModule.Init(ctx); err != nil {
		return fmt.Errorf("init repository module: %w", err)
	}
	return app.metrics.RegisterDBStats("postgres", repoModule.SQLDB())
}

// registerMetrics registers and initializes the metrics module when enabled.
// Other modules receive their instrumentation from app.metrics (nil-safe), and
// modules with their own collectors register them on app.metrics.Registerer().
func (app *App) registerMetrics() error {
	if app.config.Metrics == nil || !app.config.Metrics.Enabled {
		return nil
	}

	logger.Log().Info("metrics enabled, registering metrics module")

	metricsModule, err := metrics.NewModule(app.config.Metrics)
	if err != nil {
		return fmt.Errorf("create metrics module: %w", err)
	}
	app.modules.Register(metricsModule)

	if err := metricsModule.Init(context.Background()); err != nil {
		return fmt.Errorf("init metrics module: %w", err)
	}

	app.metrics = metricsModule
	return nil
}

// Serve starts all modules and blocks until a shutdown signal is received
// (returns nil) or a module fails at runtime (returns the error, so the
// process exits non-zero). The caller is responsible for calling Stop.
func (app *App) Serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
	defer stop()

	return app.serve(ctx)
}

// serve starts all modules and waits for ctx to be done or a module to fail.
func (app *App) serve(ctx context.Context) error {
	if err := app.modules.StartAll(ctx); err != nil {
		return fmt.Errorf("start modules: %w", err)
	}

	logger.Log().Info("application is running, press Ctrl+C to stop")

	select {
	case <-ctx.Done():
		logger.Log().Info("shutdown signal received, stopping gracefully...")
		return nil
	case err := <-app.modules.Fatal():
		logger.Log().Errorf("stopping application: %v", err)
		return err
	}
}

// Stop gracefully shuts down all modules.
func (app *App) Stop() error {
	// Fail readiness first, then (optionally) wait so the pod leaves the
	// Service endpoints while its transports still serve. The delay is capped
	// by health.MaxShutdownDelay and does not use the modules' stop budget.
	app.modules.BeginShutdown()
	if app.health != nil {
		if delay := app.health.ShutdownDelay(); delay > 0 {
			logger.Log().Infof("readiness off, waiting %s before stopping modules", delay)
			time.Sleep(delay)
		}
	}

	// The modules get their own 30s to stop, after the delay.
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	return app.modules.StopAll(ctx)
}

// stopTimeout bounds StopAll during graceful shutdown.
const stopTimeout = 30 * time.Second

// Config returns the application configuration.
func (app *App) Config() *config.Scheme {
	return app.config
}

// Version returns the application version string.
func (app *App) Version() string {
	return app.version.String()
}

// Modules returns the module manager (useful for health checks).
func (app *App) Modules() *module.Manager {
	return app.modules
}

// GRPCClients returns the named gRPC clients. Fetch a typed client with
// grpcclient.Client(app.GRPCClients(), "<name>", <pb>.New<Service>Client).
func (app *App) GRPCClients() *grpcclientmod.Clients {
	return app.grpcClients
}

// Service returns the service instance.
// Service is always registered; methods may fail if dependencies are unavailable.
func (app *App) Service() service.IService {
	return app.svc
}

// NATS returns the NATS JetStream module, or nil when it is disabled.
func (app *App) NATS() *natsmod.Module {
	return app.nats
}

// CreateAddr creates an address string from host and port.
func CreateAddr(host string, port int) string {
	return fmt.Sprintf("%s:%v", host, port)
}
