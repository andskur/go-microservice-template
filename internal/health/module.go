// Package health implements the plaintext health port: a small HTTP server
// for Kubernetes liveness and readiness probes.
//
// It runs its own http.Server, separate from the HTTP API module, so the
// probes keep working when the API and gRPC transports require mTLS (which
// the kubelet cannot speak). The port carries no API traffic and must not be
// exposed by the Kubernetes Service.
//
// Endpoints:
//
//	GET /health  liveness:  200 while the process runs, also during the
//	             shutdown drain (until the listener closes).
//	GET /ready   readiness: 200 only when every registered module's HealthCheck
//	             passes; 503 as soon as shutdown begins.
//
// Readiness reflects this pod's own state, never upstream health: modules such
// as the gRPC client report healthy while a peer is down, so a peer outage
// does not take every caller out of the Service. A module whose failure must
// not fail /ready either (for example a cache behind a fail-open feature)
// implements ReadinessExempter, or is listed in health.readiness_exempt; its
// status still shows in the /ready body.
package health

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync/atomic"
	"time"

	"microservice-template/config"
	"microservice-template/internal/module"
	"microservice-template/pkg/logger"
)

// Probe paths served on the health port.
const (
	LivenessPath  = "/health"
	ReadinessPath = "/ready"
)

// Status values used in probe responses.
const (
	StatusOK       = "ok"
	StatusFailing  = "failing"
	StatusStopping = "stopping"
	// StatusFailingExempt marks a failing module that is readiness exempt:
	// reported, but it does not fail /ready.
	StatusFailingExempt = "failing_exempt"
)

// Tight timeouts: probes are tiny requests from the kubelet, and a probe
// that takes longer than its timeoutSeconds counts as a failure anyway.
const (
	// Budget for the module checks of one /ready. The checks run concurrently
	// and a check still running at the deadline counts as failing, so /ready
	// answers in about 1s even when a module hangs, well inside a 2s probe
	// timeoutSeconds. A hanging readiness-exempt module does not fail /ready.
	checkTimeout      = 1 * time.Second
	readHeaderTimeout = 2 * time.Second
	readTimeout       = 2 * time.Second
	writeTimeout      = 5 * time.Second // > checkTimeout so a slow /ready still gets its 503 out
	idleTimeout       = 30 * time.Second
	maxHeaderBytes    = 8 << 10
)

// MaxShutdownDelay caps health.shutdown_delay, so a typo (e.g. 5m) cannot hold
// the pod in the drain until the kubelet kills it.
const MaxShutdownDelay = 30 * time.Second

// Checker is the view of the module manager the health port needs.
// *module.Manager satisfies it.
type Checker interface {
	// HealthCheckAll returns each module's HealthCheck result (nil = healthy).
	HealthCheckAll(ctx context.Context) map[string]error
	// Stopping reports whether application shutdown has begun.
	Stopping() bool
	// List returns the registered modules (used to find ReadinessExempter).
	List() []module.Module
}

// ReadinessExempter is implemented by modules whose health must not fail the
// readiness probe: the pod can still serve its traffic while the module is
// down (e.g. Redis behind a fail-open rate limiter). The module's HealthCheck
// is still run and reported in the /ready body.
type ReadinessExempter interface {
	ReadinessExempt() bool
}

// Response is the JSON body of both probes. Modules is set only by /ready and
// holds a status per module; error details are logged, never returned.
type Response struct {
	Modules map[string]string `json:"modules,omitempty"`
	Status  string            `json:"status"`
}

// Module implements module.Module for the health port.
type Module struct {
	config        *config.HealthConfig
	checker       Checker
	exempt        map[string]bool // module names from health.readiness_exempt
	server        *http.Server
	listener      net.Listener
	failed        chan error
	addr          atomic.Pointer[net.Addr] // set once listening; read concurrently
	shutdownDelay time.Duration
	serving       atomic.Bool
}

// NewModule creates the health port module. checker is usually the
// application's module manager.
func NewModule(cfg *config.HealthConfig, checker Checker) *Module {
	return &Module{config: cfg, checker: checker}
}

// Name returns the module identifier.
func (m *Module) Name() string {
	return "health"
}

// Init validates the config and prepares the server.
func (m *Module) Init(_ context.Context) error {
	if m.config == nil {
		return errors.New("health config is required")
	}
	if m.checker == nil {
		return errors.New("health checker is required")
	}
	if m.config.Port < 0 || m.config.Port > 65535 {
		return fmt.Errorf("health port must be between 0 and 65535 (0 = random free port)")
	}

	delay := m.config.ShutdownDelay
	if delay == "" {
		delay = "0s"
	}
	d, err := time.ParseDuration(delay)
	if err != nil {
		return fmt.Errorf("parse health shutdown_delay: %w", err)
	}
	if d < 0 {
		return fmt.Errorf("health shutdown_delay must not be negative")
	}
	if d > MaxShutdownDelay {
		return fmt.Errorf("health shutdown_delay must be at most %s, got %s", MaxShutdownDelay, d)
	}
	m.shutdownDelay = d

	m.exempt = make(map[string]bool, len(m.config.ReadinessExempt))
	for _, name := range m.config.ReadinessExempt {
		m.exempt[name] = true
	}

	m.server = &http.Server{
		Addr:              net.JoinHostPort(m.config.Host, strconv.Itoa(m.config.Port)),
		Handler:           m.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}

	logger.Log().Infof("health port configured on %s", m.server.Addr)
	return nil
}

// Handler returns the probe handler (exposed for tests).
func (m *Module) Handler() http.Handler {
	mux := http.NewServeMux()
	// A GET pattern also matches HEAD; other methods get 405.
	mux.HandleFunc("GET "+LivenessPath, m.live)
	mux.HandleFunc("GET "+ReadinessPath, m.ready)
	return mux
}

// Start binds the listen address and serves in the background. A bind error
// fails Start; a later serve error is reported through Failed.
func (m *Module) Start(ctx context.Context) error {
	if m.server == nil {
		return errors.New("health module not initialized")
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

		logger.Log().Infof("health port listening on %s", listener.Addr())
		if err := m.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.failed <- fmt.Errorf("health server: %w", err)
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

// ShutdownDelay is how long the application should keep its transports up
// after shutdown begins, while /ready reports 503. It is zero unless the
// health port is serving.
func (m *Module) ShutdownDelay() time.Duration {
	if !m.serving.Load() {
		return 0
	}
	return m.shutdownDelay
}

// Stop shuts the server down. Register the module first so it stops last.
func (m *Module) Stop(ctx context.Context) error {
	if m.server == nil || m.listener == nil {
		return nil
	}
	if err := m.server.Shutdown(ctx); err != nil {
		return fmt.Errorf("shutdown health server: %w", err)
	}
	logger.Log().Info("health port stopped")
	return nil
}

// HealthCheck reports whether the health port is serving.
func (m *Module) HealthCheck(_ context.Context) error {
	if !m.serving.Load() {
		return errors.New("health server not serving")
	}
	return nil
}

// live answers the liveness probe. It stays 200 during the shutdown drain:
// failing liveness gains nothing there (/ready already reports the drain), and
// a long drain could otherwise get the container killed mid-shutdown. The
// probe stops answering when the listener closes, as the module stops last.
func (m *Module) live(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, Response{Status: StatusOK})
}

// ready answers the readiness probe from the modules' own health checks.
func (m *Module) ready(w http.ResponseWriter, r *http.Request) {
	if m.checker.Stopping() {
		writeJSON(w, http.StatusServiceUnavailable, Response{Status: StatusStopping})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), checkTimeout)
	defer cancel()

	results := m.checker.HealthCheckAll(ctx)
	exempt := m.exemptModules()
	resp := Response{Status: StatusOK, Modules: make(map[string]string, len(results))}

	names := make([]string, 0, len(results))
	for name := range results {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		if err := results[name]; err != nil {
			if exempt[name] {
				logger.Log().Warnf("readiness: module %s failing (readiness exempt): %v", name, err)
				resp.Modules[name] = StatusFailingExempt
				continue
			}
			logger.Log().Warnf("readiness: module %s failing: %v", name, err)
			resp.Modules[name] = StatusFailing
			resp.Status = StatusFailing
			continue
		}
		resp.Modules[name] = StatusOK
	}

	// Shutdown may have begun while the checks ran.
	if m.checker.Stopping() {
		resp.Status = StatusStopping
	}

	code := http.StatusOK
	if resp.Status != StatusOK {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, resp)
}

// exemptModules returns the names of modules whose failure does not fail
// /ready: those listed in health.readiness_exempt plus those implementing
// ReadinessExempter that return true.
func (m *Module) exemptModules() map[string]bool {
	exempt := make(map[string]bool, len(m.exempt))
	for name := range m.exempt {
		exempt[name] = true
	}
	for _, mod := range m.checker.List() {
		if e, ok := mod.(ReadinessExempter); ok && e.ReadinessExempt() {
			exempt[mod.Name()] = true
		}
	}
	return exempt
}

func writeJSON(w http.ResponseWriter, code int, body Response) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		logger.Log().Debugf("write health response: %v", err)
	}
}
