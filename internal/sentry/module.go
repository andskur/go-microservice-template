// Package sentry implements the optional Sentry error reporting module.
//
// The module owns its own Sentry hub (no global SDK state) and implements
// reporter.ErrorReporter, which is injected into the HTTP/gRPC recovery
// handlers and the module manager.
package sentry

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	sentrygo "github.com/getsentry/sentry-go"

	"microservice-template/config"
	"microservice-template/internal/reporter"
	"microservice-template/pkg/logger"
)

// EventFilter inspects an event (error event or transaction) after the
// built-in scrubber has run. It may modify the event and return it, or return
// nil to drop it. Filters must be safe for concurrent use.
type EventFilter func(event *sentrygo.Event, hint *sentrygo.EventHint) *sentrygo.Event

// Option configures a Module.
type Option func(*Module)

// WithEventFilter adds a filter that runs after the built-in scrubber, in the
// order the options are given. Services use it to redact or drop events that
// could carry personal data, e.g. error messages built from user input.
func WithEventFilter(filter EventFilter) Option {
	return func(m *Module) {
		if filter != nil {
			m.filters = append(m.filters, filter)
		}
	}
}

// Module implements module.Module and reporter.ErrorReporter using Sentry.
type Module struct {
	config      *config.SentryConfig
	transport   sentrygo.Transport           // nil = SDK default HTTP transport (tests inject a fake)
	hub         atomic.Pointer[sentrygo.Hub] // set by Init, cleared by Stop; read concurrently
	environment string
	release     string
	filters     []EventFilter // run after scrubEvent; fixed after NewModule
}

var _ reporter.ErrorReporter = (*Module)(nil)

// NewModule creates a Sentry module. environment is used when
// cfg.Environment is empty; release should be the version tag (vX.Y.Z), the
// same tag the release workflow uses for the git tag and the container image.
func NewModule(cfg *config.SentryConfig, environment, release string, opts ...Option) *Module {
	env := environment
	if cfg != nil && cfg.Environment != "" {
		env = cfg.Environment
	}

	m := &Module{
		config:      cfg,
		environment: env,
		release:     release,
	}
	for _, opt := range opts {
		opt(m)
	}

	return m
}

// Name returns the module identifier.
func (m *Module) Name() string {
	return "sentry"
}

// Init validates the configuration and creates the Sentry client. Idempotent.
func (m *Module) Init(_ context.Context) error {
	if m.hub.Load() != nil {
		return nil
	}

	logger.Log().Infof("initializing %s module", m.Name())

	if err := validate(m.config); err != nil {
		return fmt.Errorf("validate sentry config: %w", err)
	}

	client, err := sentrygo.NewClient(sentrygo.ClientOptions{
		Dsn:              m.config.DSN,
		Environment:      m.environment,
		Release:          m.release,
		SampleRate:       m.config.SampleRate,
		EnableTracing:    m.config.TracesSampleRate > 0,
		TracesSampleRate: m.config.TracesSampleRate,
		AttachStacktrace: true,
		// SendDefaultPII stays false (its zero value); DataCollection is its
		// successor and is set explicitly so the SDK never collects user
		// info, cookies, headers, bodies or query strings on its own.
		DataCollection:        noDataCollection(),
		BeforeSend:            m.beforeSend,
		BeforeSendTransaction: m.beforeSend,
		BeforeBreadcrumb:      dropBreadcrumb,
		MaxBreadcrumbs:        -1, // negative = breadcrumbs disabled
		Transport:             m.transport,
	})
	if err != nil {
		return fmt.Errorf("create sentry client: %w", err)
	}

	m.hub.Store(sentrygo.NewHub(client, sentrygo.NewScope()))

	logger.Log().Infof("%s module initialized (environment %q, release %q)", m.Name(), m.environment, m.release)
	return nil
}

// Start is a no-op: the client is ready after Init.
func (m *Module) Start(_ context.Context) error {
	return nil
}

// Stop flushes buffered events, waiting at most until ctx is done, and closes
// the client. Safe to call multiple times or without Init.
func (m *Module) Stop(ctx context.Context) error {
	hub := m.hub.Swap(nil)
	if hub == nil {
		return nil
	}

	logger.Log().Infof("stopping %s module", m.Name())

	flushed := hub.FlushWithContext(ctx)
	if client := hub.Client(); client != nil {
		client.Close()
	}

	if !flushed {
		return errors.New("sentry flush: timed out, some events may be lost")
	}

	logger.Log().Infof("%s module stopped", m.Name())
	return nil
}

// HealthCheck reports whether the client is initialized. It never calls the
// Sentry API: an unreachable Sentry must not make the service unhealthy.
func (m *Module) HealthCheck(_ context.Context) error {
	if m.hub.Load() == nil {
		return errors.New("sentry client not initialized")
	}
	return nil
}

// CaptureException implements reporter.ErrorReporter. The error message (and
// the messages of wrapped errors) is sent as is: it must not contain personal
// data. Use an event filter (WithEventFilter) to redact what cannot be avoided.
func (m *Module) CaptureException(ctx context.Context, err error) {
	if err == nil {
		return
	}
	if hub := m.eventHub(ctx); hub != nil {
		hub.CaptureException(err)
	}
}

// Recover implements reporter.ErrorReporter.
//
// Errors and strings are reported as they are (their text must not contain
// personal data). Any other panic value is reported by its type only, e.g.
// "panic of type handlers.request": the SDK would otherwise dump the whole
// value with %#v, including every field of a request struct.
func (m *Module) Recover(ctx context.Context, recovered any) {
	if recovered == nil {
		return
	}
	if hub := m.eventHub(ctx); hub != nil {
		hub.RecoverWithContext(ctx, safePanicValue(recovered))
	}
}

// safePanicValue keeps errors and strings and replaces any other value by a
// description of its type.
func safePanicValue(recovered any) any {
	switch v := recovered.(type) {
	case error, string:
		return v
	default:
		return fmt.Sprintf("panic of type %T", v)
	}
}

// beforeSend runs the built-in scrubber and then the service filters. A nil
// result from any of them drops the event.
func (m *Module) beforeSend(event *sentrygo.Event, hint *sentrygo.EventHint) *sentrygo.Event {
	event = scrubEvent(event, hint)
	for _, filter := range m.filters {
		if event == nil {
			return nil
		}
		event = filter(event, hint)
	}
	return event
}

// eventHub returns a hub clone carrying the request scope from ctx (user ID
// and tags), or nil when the module is not initialized. Cloning keeps
// concurrent captures from sharing scope state.
func (m *Module) eventHub(ctx context.Context) *sentrygo.Hub {
	base := m.hub.Load()
	if base == nil {
		return nil
	}

	hub := base.Clone()
	scope := reporter.ScopeFrom(ctx)
	if id := scope.UserID(); id != "" {
		hub.Scope().SetUser(sentrygo.User{ID: id})
	}
	hub.Scope().SetTags(scope.Tags())

	return hub
}

// validate checks the module configuration.
func validate(cfg *config.SentryConfig) error {
	if cfg == nil {
		return errors.New("sentry config is required")
	}
	if strings.TrimSpace(cfg.DSN) == "" {
		return errors.New("sentry.dsn is required when sentry is enabled")
	}
	if cfg.SampleRate <= 0 || cfg.SampleRate > 1 {
		return fmt.Errorf("sentry.sample_rate must be in (0, 1], got %v", cfg.SampleRate)
	}
	if cfg.TracesSampleRate < 0 || cfg.TracesSampleRate > 1 {
		return fmt.Errorf("sentry.traces_sample_rate must be in [0, 1], got %v", cfg.TracesSampleRate)
	}
	return nil
}
