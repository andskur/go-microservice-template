// Package nats provides an optional NATS JetStream module: connection
// management, idempotent stream/consumer setup, a retrying publisher and a
// durable pull-consumer runner for background workers.
package nats

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"microservice-template/config"
	"microservice-template/internal/reporter"
	"microservice-template/pkg/logger"
)

// defaultPingTimeout bounds Ping when neither ctx nor connect_timeout sets one.
const defaultPingTimeout = 5 * time.Second

// Module implements module.Module for NATS JetStream.
type Module struct {
	runCtx      context.Context
	reporter    reporter.ErrorReporter // handler panics; nil = not reported
	config      *config.NATSConfig
	nc          *natsgo.Conn
	js          jetstream.JetStream
	runCancel   context.CancelFunc
	closed      chan struct{}
	subs        map[string]subscription
	consumers   map[string]jetstream.Consumer
	workers     map[string]int
	consumeCtxs []jetstream.ConsumeContext
	settings    settings
	inflight    sync.WaitGroup
	mu          sync.Mutex
	started     bool
	stopped     bool
}

// NewModule creates a new NATS module instance.
func NewModule(cfg *config.NATSConfig) *Module {
	return &Module{
		config:    cfg,
		subs:      make(map[string]subscription),
		consumers: make(map[string]jetstream.Consumer),
		workers:   make(map[string]int),
	}
}

// SetErrorReporter sets the reporter for handler panics (optional; nil = not
// reported). Must be called before Start.
func (m *Module) SetErrorReporter(rep reporter.ErrorReporter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reporter = rep
}

// Name returns the module identifier.
func (m *Module) Name() string {
	return "nats"
}

// Init connects to NATS and creates or updates the configured streams and consumers.
func (m *Module) Init(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.nc != nil {
		return nil
	}

	logger.Log().Infof("initializing %s module (url %s)", m.Name(), redactURLs(m.config.URL))

	s, err := parseSettings(m.config)
	if err != nil {
		return err
	}
	m.settings = s

	closed := make(chan struct{})
	nc, err := natsgo.Connect(m.config.URL, m.connectOptions(closed)...)
	if err != nil {
		return fmt.Errorf("connect to nats: %w", err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return fmt.Errorf("create jetstream context: %w", err)
	}
	m.nc, m.js, m.closed = nc, js, closed

	if err := m.setupJetStream(ctx); err != nil {
		nc.Close()
		m.nc, m.js = nil, nil
		return err
	}

	logger.Log().Infof("%s module initialized successfully", m.Name())
	return nil
}

// connectOptions builds NATS connection options from config.
func (m *Module) connectOptions(closed chan struct{}) []natsgo.Option {
	cfg := m.config
	opts := []natsgo.Option{
		natsgo.Name(cfg.Name),
		natsgo.MaxReconnects(cfg.MaxReconnects),
		natsgo.DisconnectErrHandler(func(_ *natsgo.Conn, err error) {
			if err != nil {
				logger.Log().Warnf("nats disconnected: %v", err)
			}
		}),
		natsgo.ReconnectHandler(func(nc *natsgo.Conn) {
			// ConnectedUrlRedacted keeps the username, which may be a token.
			logger.Log().Infof("nats reconnected to %s", redactURL(nc.ConnectedUrl()))
		}),
		natsgo.ClosedHandler(func(_ *natsgo.Conn) { close(closed) }),
	}
	if m.settings.connectTimeout > 0 {
		opts = append(opts, natsgo.Timeout(m.settings.connectTimeout))
	}
	if m.settings.reconnectWait > 0 {
		opts = append(opts, natsgo.ReconnectWait(m.settings.reconnectWait))
	}
	if cfg.User != "" {
		opts = append(opts, natsgo.UserInfo(cfg.User, cfg.Password))
	}
	if cfg.Token != "" {
		opts = append(opts, natsgo.Token(cfg.Token))
	}
	if cfg.CredsFile != "" {
		opts = append(opts, natsgo.UserCredentials(cfg.CredsFile))
	}
	if cfg.TLS.CAFile != "" {
		opts = append(opts, natsgo.RootCAs(cfg.TLS.CAFile))
	}
	if cfg.TLS.CertFile != "" {
		opts = append(opts, natsgo.ClientCert(cfg.TLS.CertFile, cfg.TLS.KeyFile))
	}
	return opts
}

// setupJetStream creates or updates the configured streams, then consumers (idempotent).
// Callers hold m.mu.
func (m *Module) setupJetStream(ctx context.Context) error {
	for _, sc := range m.config.Streams {
		if err := m.ensureStream(ctx, sc); err != nil {
			return err
		}
	}
	for _, cc := range m.config.Consumers {
		if err := m.ensureConsumer(ctx, cc); err != nil {
			return err
		}
	}
	return nil
}

// EnsureStream creates the stream or updates it in place (idempotent), with the
// same parsing and validation as the nats.streams config list. Use it when a
// service builds stream names and subjects from its own config keys, e.g. from
// env-prefixed values such as NATS_STREAM_ORACLE_PHOTO. Call it after Init.
func (m *Module) EnsureStream(ctx context.Context, cfg config.NATSStreamConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.js == nil {
		return errors.New("ensure stream: nats module not initialized")
	}
	return m.ensureStream(ctx, cfg)
}

// EnsureConsumer creates the durable pull consumer or updates it in place
// (idempotent), with the same parsing and validation as the nats.consumers
// config list (including max_deliver vs backoff and workers). Call it after
// Init and before Start, then bind a handler with RegisterHandler.
func (m *Module) EnsureConsumer(ctx context.Context, cfg config.NATSConsumerConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.js == nil {
		return errors.New("ensure consumer: nats module not initialized")
	}
	if m.started {
		return fmt.Errorf("ensure consumer %s: module already started", consumerKey(cfg.Stream, cfg.Durable))
	}
	return m.ensureConsumer(ctx, cfg)
}

// ensureStream creates or updates one stream. Callers hold m.mu.
func (m *Module) ensureStream(ctx context.Context, sc config.NATSStreamConfig) error {
	streamCfg, err := streamConfig(sc)
	if err != nil {
		return fmt.Errorf("nats stream config: %w", err)
	}
	if _, err := m.js.CreateOrUpdateStream(ctx, streamCfg); err != nil {
		return fmt.Errorf("create or update stream %s: %w", streamCfg.Name, err)
	}
	logger.Log().Infof("nats stream %s ready (subjects %s)", streamCfg.Name, strings.Join(streamCfg.Subjects, ","))
	return nil
}

// ensureConsumer creates or updates one durable consumer and records it for
// Start. Callers hold m.mu.
func (m *Module) ensureConsumer(ctx context.Context, cc config.NATSConsumerConfig) error {
	consCfg, err := consumerConfig(cc)
	if err != nil {
		return fmt.Errorf("nats consumer config: %w", err)
	}
	key := consumerKey(cc.Stream, cc.Durable)
	cons, err := m.js.CreateOrUpdateConsumer(ctx, cc.Stream, consCfg)
	if err != nil {
		return fmt.Errorf("create or update consumer %s: %w", key, err)
	}
	m.consumers[key] = cons
	m.workers[key] = cc.Workers
	logger.Log().Infof("nats consumer %s ready", key)
	return nil
}

// Start starts the pull-consumer runners for all registered handlers.
func (m *Module) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	logger.Log().Infof("starting %s module", m.Name())
	if m.js == nil {
		return errors.New("nats module not initialized")
	}
	if m.started {
		return nil
	}

	// Handlers outlive the start context; Stop cancels runCtx if its deadline expires.
	m.runCtx, m.runCancel = context.WithCancel(context.WithoutCancel(ctx))
	m.started = true

	for key := range m.consumers {
		if _, ok := m.subs[key]; !ok {
			logger.Log().Warnf("nats consumer %s has no registered handler; not consuming", key)
		}
	}
	if err := m.startConsumers(ctx); err != nil {
		m.stopConsumers()
		return err
	}
	return nil
}

// stopConsumers stops all consume contexts. Buffered, unprocessed messages are
// discarded and redelivered by the server after ack_wait.
func (m *Module) stopConsumers() {
	for _, cc := range m.consumeCtxs {
		cc.Stop()
	}
}

// Stop stops consuming, waits for in-flight handlers (bounded by ctx) and
// drains the connection so pending publishes are flushed. It is idempotent.
func (m *Module) Stop(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	logger.Log().Infof("stopping %s module", m.Name())
	if m.nc == nil || m.stopped {
		return nil
	}
	m.stopped = true

	m.stopConsumers()

	var errs []error
	if err := m.waitInflight(ctx); err != nil {
		errs = append(errs, err)
	}
	if m.runCancel != nil {
		m.runCancel()
	}

	if err := m.nc.Drain(); err != nil {
		errs = append(errs, fmt.Errorf("drain nats connection: %w", err))
		m.nc.Close()
	}
	select {
	case <-m.closed:
	case <-ctx.Done():
		m.nc.Close()
		errs = append(errs, fmt.Errorf("drain nats connection: %w", ctx.Err()))
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	logger.Log().Info("nats connection closed")
	return nil
}

// waitInflight waits until all consume contexts are closed and in-flight handlers returned.
func (m *Module) waitInflight(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		for _, cc := range m.consumeCtxs {
			<-cc.Closed()
		}
		m.inflight.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for in-flight nats handlers: %w", ctx.Err())
	}
}

// HealthCheck reports the module's own state: it fails only before Init or
// once the connection is closed (after Stop, or when max_reconnects is used
// up). A temporary disconnect does not fail it: the client reconnects on its
// own and buffers publishes meanwhile, and a NATS blip must not take every pod
// out of rotation. Disconnects and reconnects are logged; use Ping or
// Conn().Status() to check reachability of the server.
func (m *Module) HealthCheck(_ context.Context) error {
	if m.nc == nil {
		return errors.New("nats not initialized")
	}
	if m.nc.IsClosed() {
		return errors.New("nats connection closed")
	}
	return nil
}

// Ping round-trips to the server (bounded by ctx) to check that NATS is
// reachable right now. Without a ctx deadline it uses nats.connect_timeout
// (or 5s). It is not part of HealthCheck.
func (m *Module) Ping(ctx context.Context) error {
	if m.nc == nil {
		return errors.New("nats not initialized")
	}
	if _, ok := ctx.Deadline(); !ok {
		timeout := m.settings.connectTimeout
		if timeout <= 0 {
			timeout = defaultPingTimeout
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	if err := m.nc.FlushWithContext(ctx); err != nil {
		return fmt.Errorf("ping nats: %w", err)
	}
	return nil
}

// JetStream returns the JetStream handle for advanced use (KV, object store, ad-hoc consumers).
func (m *Module) JetStream() jetstream.JetStream {
	return m.js
}

// Conn returns the underlying NATS connection (core NATS request/reply, subscriptions).
func (m *Module) Conn() *natsgo.Conn {
	return m.nc
}
