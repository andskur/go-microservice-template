// Package metrics implements the optional Prometheus metrics module.
//
// The module owns a private (non-global) Prometheus registry with Go runtime
// and process collectors, creates the HTTP and gRPC instrumentation that the
// transports use, and serves the registry on its own port, separate from the
// public HTTP server.
//
// When metrics are disabled the application keeps a nil *Module. Every
// accessor is nil-safe and returns nil, and the transports treat nil
// instrumentation as a no-op, so disabled metrics cost nothing.
package metrics

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	grpcprom "github.com/grpc-ecosystem/go-grpc-middleware/providers/prometheus"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"microservice-template/config"
	"microservice-template/pkg/logger"
)

const (
	// readHeaderTimeout bounds how long a scraper may take to send request headers.
	readHeaderTimeout = 10 * time.Second
	// scrapeTimeout bounds how long gathering and encoding one scrape may take (503 after that).
	scrapeTimeout = 10 * time.Second
	// writeTimeout bounds the whole response write; it must exceed scrapeTimeout.
	writeTimeout = scrapeTimeout + 5*time.Second
	// idleTimeout closes keep-alive connections of scrapers that stopped sending requests.
	idleTimeout = 60 * time.Second
	// maxScrapesInFlight caps concurrent scrapes; extra ones get 503 instead of piling up goroutines.
	maxScrapesInFlight = 10
)

// Module implements module.Module for the Prometheus metrics endpoint.
type Module struct {
	config     *config.MetricsConfig
	registry   *prometheus.Registry
	http       *HTTPMetrics
	grpcServer *grpcprom.ServerMetrics
	grpcClient map[string]*grpcprom.ClientMetrics // per named gRPC client; guarded by clientMu
	server     *http.Server
	failed     chan error
	addr       atomic.Pointer[net.Addr] // set once listening; read concurrently
	clientMu   sync.Mutex
	serving    atomic.Bool
}

// NewModule creates the metrics module with a fresh registry holding the Go
// runtime, process, HTTP and gRPC (server and client) collectors.
func NewModule(cfg *config.MetricsConfig) (*Module, error) {
	reg := prometheus.NewRegistry()

	httpMetrics, err := NewHTTPMetrics(reg)
	if err != nil {
		return nil, fmt.Errorf("register http metrics: %w", err)
	}

	grpcServer := grpcprom.NewServerMetrics(grpcprom.WithServerHandlingTimeHistogram())

	for _, c := range []prometheus.Collector{
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		grpcServer,
	} {
		if err := reg.Register(c); err != nil {
			return nil, fmt.Errorf("register collector: %w", err)
		}
	}

	return &Module{
		config:     cfg,
		registry:   reg,
		http:       httpMetrics,
		grpcServer: grpcServer,
		grpcClient: map[string]*grpcprom.ClientMetrics{},
	}, nil
}

// Registerer returns the registerer other modules use to add their own
// collectors (e.g. a message consumer). Returns nil when m is nil (disabled).
func (m *Module) Registerer() prometheus.Registerer {
	if m == nil {
		return nil
	}
	return m.registry
}

// Handler returns the HTTP handler exposing the registry.
func (m *Module) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{
		Registry:            m.registry,
		Timeout:             scrapeTimeout,
		MaxRequestsInFlight: maxScrapesInFlight,
	})
}

// HTTP returns the HTTP server instrumentation (nil when m is nil).
func (m *Module) HTTP() *HTTPMetrics {
	if m == nil {
		return nil
	}
	return m.http
}

// GRPCServer returns the gRPC server interceptor metrics (nil when m is nil).
func (m *Module) GRPCServer() *grpcprom.ServerMetrics {
	if m == nil {
		return nil
	}
	return m.grpcServer
}

// GRPCClientLabel is the label carrying the configured name of a gRPC client
// (the <name> in grpc_clients.<name>) on the grpc_client_* metrics.
const GRPCClientLabel = "grpc_client"

// GRPCClient returns the gRPC client interceptor metrics for the client called
// name, labeled grpc_client=<name>. The collector is created and registered on
// first use; later calls with the same name return it. Returns nil, nil when m
// is nil (disabled).
func (m *Module) GRPCClient(name string) (*grpcprom.ClientMetrics, error) {
	if m == nil {
		return nil, nil
	}

	m.clientMu.Lock()
	defer m.clientMu.Unlock()

	if cm, ok := m.grpcClient[name]; ok {
		return cm, nil
	}

	labels := prometheus.Labels{GRPCClientLabel: name}
	cm := grpcprom.NewClientMetrics(
		grpcprom.WithClientCounterOptions(grpcprom.WithConstLabels(labels)),
		grpcprom.WithClientHandlingTimeHistogram(grpcprom.WithHistogramConstLabels(labels)),
	)
	if err := m.registry.Register(cm); err != nil {
		return nil, fmt.Errorf("register grpc client metrics %q: %w", name, err)
	}
	m.grpcClient[name] = cm
	return cm, nil
}

// RegisterDBStats exports the database/sql pool stats of db (sql.DBStats) with
// client_golang's standard collector: go_sql_* metrics with the const label
// db_name=name. name must be a fixed identifier such as "postgres", never a DSN
// or anything carrying credentials. No-op when m or db is nil.
func (m *Module) RegisterDBStats(name string, db *sql.DB) error {
	if m == nil || db == nil {
		return nil
	}
	if err := m.registry.Register(collectors.NewDBStatsCollector(db, name)); err != nil {
		return fmt.Errorf("register db stats %q: %w", name, err)
	}
	return nil
}

// Name returns the module identifier.
func (m *Module) Name() string {
	return "metrics"
}

// Init validates the configuration and prepares the metrics server.
func (m *Module) Init(_ context.Context) error {
	logger.Log().Infof("initializing %s module", m.Name())

	if m.config.Host == "" {
		return errors.New("metrics host is required")
	}
	if m.config.Port < 0 || m.config.Port > 65535 {
		return errors.New("metrics port must be between 0 and 65535 (0 = random free port)")
	}
	if !strings.HasPrefix(m.config.Path, "/") {
		return fmt.Errorf("metrics path must start with '/', got %q", m.config.Path)
	}

	mux := http.NewServeMux()
	mux.Handle(m.config.Path, m.Handler())

	m.server = &http.Server{
		Addr:              net.JoinHostPort(m.config.Host, strconv.Itoa(m.config.Port)),
		Handler:           mux,
		ReadHeaderTimeout: readHeaderTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}

	logger.Log().Infof("metrics endpoint configured on %s%s", m.server.Addr, m.config.Path)
	return nil
}

// Start binds the listen address and serves metrics in the background.
func (m *Module) Start(ctx context.Context) error {
	if m.server == nil {
		return errors.New("metrics module not initialized")
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", m.server.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", m.server.Addr, err)
	}

	addr := listener.Addr()
	m.addr.Store(&addr)
	m.failed = make(chan error, 1)
	m.serving.Store(true)

	go m.serve(listener)

	return nil
}

// serve runs the metrics server until it is shut down.
func (m *Module) serve(listener net.Listener) {
	defer close(m.failed)
	defer m.serving.Store(false)

	logger.Log().Infof("metrics server listening on %s%s", listener.Addr(), m.config.Path)
	if err := m.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		m.failed <- fmt.Errorf("metrics server: %w", err)
	}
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

// Stop gracefully shuts down the metrics server. Safe to call without Start.
func (m *Module) Stop(ctx context.Context) error {
	logger.Log().Infof("stopping %s module", m.Name())

	if m.server == nil || m.Addr() == nil {
		return nil
	}
	if err := m.server.Shutdown(ctx); err != nil {
		return fmt.Errorf("shutdown metrics server: %w", err)
	}
	return nil
}

// HealthCheck reports whether the metrics server is serving. It checks only
// this module's own listener, never the scraper.
func (m *Module) HealthCheck(_ context.Context) error {
	if !m.serving.Load() {
		return errors.New("metrics server not serving")
	}
	return nil
}

// ReadinessExempt keeps a stopped metrics server from failing /ready on the
// health port (see health.ReadinessExempter): the pod still serves traffic
// without its scrape endpoint. The status still shows in the /ready body, and
// a serve error stops the app through Failed.
func (m *Module) ReadinessExempt() bool {
	return true
}
