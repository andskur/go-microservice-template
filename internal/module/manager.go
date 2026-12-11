package module

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"microservice-template/internal/reporter"
	"microservice-template/pkg/logger"
)

// Manager orchestrates the lifecycle of registered modules.
type Manager struct {
	reporter reporter.ErrorReporter
	fatal    chan error
	modules  []Module
	mu       sync.RWMutex
	stopping atomic.Bool
}

// NewManager creates a new module manager.
func NewManager() *Manager {
	return &Manager{
		modules:  make([]Module, 0),
		fatal:    make(chan error, 1),
		reporter: reporter.Nop{},
	}
}

// SetErrorReporter sets the reporter for module failures (runtime failures,
// start and stop errors). nil disables reporting.
func (m *Manager) SetErrorReporter(rep reporter.ErrorReporter) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.reporter = reporter.OrNop(rep)
}

// errorReporter returns the configured reporter.
func (m *Manager) errorReporter() reporter.ErrorReporter {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.reporter
}

// Fatal delivers the first fatal runtime error reported by a started module
// that implements Failer (e.g. a server that stopped serving unexpectedly).
func (m *Manager) Fatal() <-chan error {
	return m.fatal
}

// watch forwards a module's runtime failures to the fatal channel.
func (m *Manager) watch(ctx context.Context, mod Module, f Failer) {
	// Report with a context that outlives shutdown of the start context.
	ctx = context.WithoutCancel(ctx)

	for err := range f.Failed() {
		if err == nil {
			continue
		}
		logger.Log().Errorf("module %s failed: %v", mod.Name(), err)
		fatal := fmt.Errorf("module %s failed: %w", mod.Name(), err)
		m.errorReporter().CaptureException(ctx, fatal)
		select {
		case m.fatal <- fatal:
		default: // a fatal error is already pending
		}
	}
}

// Register adds a module to the manager.
// Modules will be initialized, started, and stopped in registration order.
// Stop will be called in reverse order for proper cleanup.
func (m *Manager) Register(module Module) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.modules = append(m.modules, module)
}

// InitAll initializes all registered modules in registration order.
// If any module fails to initialize, the process stops and returns the error.
func (m *Manager) InitAll(ctx context.Context) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, mod := range m.modules {
		if err := mod.Init(ctx); err != nil {
			return fmt.Errorf("failed to init module %s: %w", mod.Name(), err)
		}
	}

	logger.Log().Info("all modules initialized successfully")
	return nil
}

// StartAll starts all registered modules in registration order.
// If any module fails to start, the process stops and returns the error.
func (m *Manager) StartAll(ctx context.Context) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, mod := range m.modules {
		logger.Log().Infof("starting module: %s", mod.Name())
		if err := mod.Start(ctx); err != nil {
			err = fmt.Errorf("failed to start module %s: %w", mod.Name(), err)
			m.reporter.CaptureException(ctx, err)
			return err
		}
		if f, ok := mod.(Failer); ok {
			go m.watch(ctx, mod, f)
		}
	}

	logger.Log().Info("all modules started successfully")
	return nil
}

// BeginShutdown marks the application as shutting down, before any module is
// stopped. Readiness probes (see the health module) report 503 from here on,
// so the pod leaves the Service endpoints while its transports still serve.
// StopAll calls it too; calling it more than once is safe.
func (m *Manager) BeginShutdown() {
	m.stopping.Store(true)
}

// Stopping reports whether shutdown has begun (BeginShutdown or StopAll).
func (m *Manager) Stopping() bool {
	return m.stopping.Load()
}

// StopAll stops all registered modules in reverse registration order.
// All modules will be stopped even if some fail - errors are logged but don't stop the process.
// This ensures proper cleanup sequence.
func (m *Manager) StopAll(ctx context.Context) error {
	m.BeginShutdown()

	m.mu.RLock()
	defer m.mu.RUnlock()

	var firstError error

	// Stop in reverse order for proper cleanup (LIFO)
	for i := len(m.modules) - 1; i >= 0; i-- {
		mod := m.modules[i]

		if err := mod.Stop(ctx); err != nil {
			logger.Log().Errorf("failed to stop module %s: %v", mod.Name(), err)
			m.reporter.CaptureException(ctx, fmt.Errorf("failed to stop module %s: %w", mod.Name(), err))
			if firstError == nil {
				firstError = err
			}
		}
	}

	if firstError != nil {
		return fmt.Errorf("one or more modules failed to stop: %w", firstError)
	}

	logger.Log().Info("all modules stopped successfully")
	return nil
}

// HealthCheckAll checks the health of all registered modules.
// Returns a map of module names to their health check results.
// Modules that are healthy will have nil error.
//
// The checks run concurrently, so a slow module does not use up the budget of
// the others. HealthCheckAll returns by the time ctx is done: a module whose
// check has not returned by then gets an error wrapping ctx.Err(), even if it
// ignores ctx (its check keeps running in the background and is dropped).
func (m *Manager) HealthCheckAll(ctx context.Context) map[string]error {
	mods := m.List()

	type result struct {
		err  error
		name string
	}
	ch := make(chan result, len(mods)) // buffered: late checks never block
	for _, mod := range mods {
		go func(mod Module) {
			ch <- result{name: mod.Name(), err: mod.HealthCheck(ctx)}
		}(mod)
	}

	results := make(map[string]error, len(mods))
	for range mods {
		select {
		case r := <-ch:
			results[r.name] = r.err
		case <-ctx.Done():
			for _, mod := range mods {
				if _, done := results[mod.Name()]; !done {
					results[mod.Name()] = fmt.Errorf("health check did not finish: %w", ctx.Err())
				}
			}
			return results
		}
	}

	return results
}

// List returns a snapshot of registered modules in order.
func (m *Manager) List() []Module {
	m.mu.RLock()
	defer m.mu.RUnlock()

	mods := make([]Module, len(m.modules))
	copy(mods, m.modules)
	return mods
}

// Count returns the number of registered modules.
func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.modules)
}
