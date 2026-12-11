package nats

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"microservice-template/config"
	"microservice-template/pkg/logger"
)

const (
	testStream  = "JOBS"
	testDurable = "worker"
	testSubject = "jobs.email"
)

// runServer starts an embedded JetStream-enabled NATS server on a random port.
func runServer(t *testing.T) *server.Server {
	t.Helper()

	srv, err := server.NewServer(&server.Options{
		Host:      "127.0.0.1",
		Port:      server.RANDOM_PORT,
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
		NoSigs:    true,
	})
	if err != nil {
		t.Fatalf("new nats server: %v", err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server not ready")
	}
	t.Cleanup(srv.Shutdown)
	return srv
}

// testConfig returns a module config with one stream and one consumer.
func testConfig(url string) *config.NATSConfig {
	return &config.NATSConfig{
		Enabled:          true,
		URL:              url,
		Name:             "test",
		ConnectTimeout:   "2s",
		ReconnectWait:    "100ms",
		MaxReconnects:    -1,
		PublishTimeout:   "2s",
		PublishRetries:   2,
		PublishRetryWait: "10ms",
		NakDelay:         "10ms",
		Streams: []config.NATSStreamConfig{{
			Name:      testStream,
			Subjects:  []string{"jobs.>"},
			Retention: "workqueue",
			Storage:   "memory",
			MaxAge:    "1h",
			Replicas:  1,
		}},
		Consumers: []config.NATSConsumerConfig{{
			Stream:        testStream,
			Durable:       testDurable,
			FilterSubject: "jobs.>",
			AckWait:       "5s",
			MaxDeliver:    3,
		}},
	}
}

// newTestModule creates and initializes a module against an embedded server.
func newTestModule(t *testing.T, cfg *config.NATSConfig) *Module {
	t.Helper()

	m := NewModule(cfg)
	if err := m.Init(context.Background()); err != nil {
		t.Fatalf("init: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = m.Stop(ctx)
	})
	return m
}

func startModule(t *testing.T, m *Module) {
	t.Helper()
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
}

// waitFor polls cond until it returns true or the timeout expires.
func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestModule_InitCreatesStreamAndConsumer(t *testing.T) {
	srv := runServer(t)
	cfg := testConfig(srv.ClientURL())
	m := newTestModule(t, cfg)

	if m.Name() != "nats" {
		t.Errorf("unexpected name %q", m.Name())
	}
	if err := m.HealthCheck(context.Background()); err != nil {
		t.Fatalf("health check: %v", err)
	}

	ctx := context.Background()
	stream, err := m.JetStream().Stream(ctx, testStream)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if got := stream.CachedInfo().Config.Retention; got != jetstream.WorkQueuePolicy {
		t.Errorf("retention = %v, want workqueue", got)
	}
	cons, err := m.JetStream().Consumer(ctx, testStream, testDurable)
	if err != nil {
		t.Fatalf("consumer: %v", err)
	}
	if got := cons.CachedInfo().Config.MaxDeliver; got != 3 {
		t.Errorf("max deliver = %d, want 3", got)
	}

	// Setup is idempotent: a second module with a changed setting updates in place.
	cfg2 := testConfig(srv.ClientURL())
	cfg2.Streams[0].MaxAge = "2h"
	m2 := newTestModule(t, cfg2)
	stream, err = m2.JetStream().Stream(ctx, testStream)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if got := stream.CachedInfo().Config.MaxAge; got != 2*time.Hour {
		t.Errorf("max age = %s, want 2h", got)
	}

	// Init on an initialized module is a no-op.
	if err := m.Init(ctx); err != nil {
		t.Fatalf("second init: %v", err)
	}
}

func TestModule_InitErrors(t *testing.T) {
	srv := runServer(t)

	tests := []struct {
		mutate func(*config.NATSConfig)
		name   string
	}{
		{name: "bad duration", mutate: func(c *config.NATSConfig) { c.ConnectTimeout = "soon" }},
		{name: "negative retries", mutate: func(c *config.NATSConfig) { c.PublishRetries = -1 }},
		{name: "unknown retention", mutate: func(c *config.NATSConfig) { c.Streams[0].Retention = "forever" }},
		{name: "unknown storage", mutate: func(c *config.NATSConfig) { c.Streams[0].Storage = "tape" }},
		{name: "stream without subjects", mutate: func(c *config.NATSConfig) { c.Streams[0].Subjects = nil }},
		{name: "consumer without durable", mutate: func(c *config.NATSConfig) { c.Consumers[0].Durable = "" }},
		{name: "backoff exceeds max deliver", mutate: func(c *config.NATSConfig) {
			c.Consumers[0].Backoff = []string{"1s", "2s", "3s"}
		}},
		{name: "user and token", mutate: func(c *config.NATSConfig) { c.User, c.Password, c.Token = "u", "p", "t" }},
		{name: "token and creds file", mutate: func(c *config.NATSConfig) { c.Token, c.CredsFile = "t", "/x.creds" }},
		{name: "user without password", mutate: func(c *config.NATSConfig) { c.User = "u" }},
		{name: "tls cert without key", mutate: func(c *config.NATSConfig) { c.TLS.CertFile = "/tls.crt" }},
		{name: "unreachable server", mutate: func(c *config.NATSConfig) {
			c.URL = "nats://127.0.0.1:1"
			c.ConnectTimeout = "200ms"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(srv.ClientURL())
			tt.mutate(cfg)
			m := NewModule(cfg)
			if err := m.Init(context.Background()); err == nil {
				_ = m.Stop(context.Background())
				t.Fatal("expected init error")
			}
			if err := m.HealthCheck(context.Background()); err == nil {
				t.Error("expected health check error after failed init")
			}
		})
	}
}

func TestModule_PublishConsumeAck(t *testing.T) {
	srv := runServer(t)
	m := newTestModule(t, testConfig(srv.ClientURL()))

	received := make(chan string, 1)
	err := m.RegisterHandler(testStream, testDurable, func(_ context.Context, msg jetstream.Msg) error {
		received <- string(msg.Data())
		return nil
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	startModule(t, m)

	ack, err := m.Publish(context.Background(), testSubject, []byte("hello"), WithExpectStream(testStream))
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if ack.Stream != testStream {
		t.Errorf("ack stream = %q", ack.Stream)
	}

	select {
	case got := <-received:
		if got != "hello" {
			t.Errorf("got %q, want hello", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("message not consumed")
	}

	// Acked message is removed from the work queue stream.
	stream, err := m.JetStream().Stream(context.Background(), testStream)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		info, err := stream.Info(context.Background())
		return err == nil && info.State.Msgs == 0
	})

	if err := m.RegisterHandler(testStream, "late", func(context.Context, jetstream.Msg) error { return nil }); err == nil {
		t.Error("expected error registering a handler after start")
	}
}

func TestModule_PublishDeduplicatesByMsgID(t *testing.T) {
	srv := runServer(t)
	m := newTestModule(t, testConfig(srv.ClientURL()))

	ctx := context.Background()
	for range 2 {
		if _, err := m.Publish(ctx, testSubject, []byte("once"), WithMsgID("order-42-created")); err != nil {
			t.Fatalf("publish: %v", err)
		}
	}
	stream, err := m.JetStream().Stream(ctx, testStream)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatalf("stream info: %v", err)
	}
	if info.State.Msgs != 1 {
		t.Errorf("stream has %d messages, want 1", info.State.Msgs)
	}
}

func TestModule_PublishErrors(t *testing.T) {
	if _, err := NewModule(&config.NATSConfig{}).Publish(context.Background(), testSubject, nil); err == nil {
		t.Error("expected error publishing on uninitialized module")
	}

	srv := runServer(t)
	m := newTestModule(t, testConfig(srv.ClientURL()))

	// No stream binds this subject: all attempts fail.
	if _, err := m.Publish(context.Background(), "unbound.subject", []byte("x")); err == nil {
		t.Error("expected error publishing to a subject without stream")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.Publish(ctx, testSubject, []byte("x")); err == nil {
		t.Error("expected error publishing with canceled context")
	}
}

func TestModule_RedeliveryAndMaxDeliver(t *testing.T) {
	tests := []struct {
		handlerErr   func(attempt int32) error
		name         string
		wantAttempts int32
	}{
		{
			name: "retry then succeed",
			handlerErr: func(a int32) error {
				if a < 2 {
					return errors.New("transient")
				}
				return nil
			},
			wantAttempts: 2,
		},
		{
			name:         "max deliver reached",
			handlerErr:   func(int32) error { return errors.New("always fails") },
			wantAttempts: 3,
		},
		{
			name:         "permanent error terminates",
			handlerErr:   func(int32) error { return Permanent(errors.New("poison")) },
			wantAttempts: 1,
		},
		{
			name:         "panic terminates",
			handlerErr:   func(int32) error { panic("boom") },
			wantAttempts: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := runServer(t)
			m := newTestModule(t, testConfig(srv.ClientURL()))

			var attempts atomic.Int32
			err := m.RegisterHandler(testStream, testDurable, func(context.Context, jetstream.Msg) error {
				return tt.handlerErr(attempts.Add(1))
			})
			if err != nil {
				t.Fatalf("register: %v", err)
			}
			startModule(t, m)

			if _, err := m.Publish(context.Background(), testSubject, []byte("job")); err != nil {
				t.Fatalf("publish: %v", err)
			}

			// The message leaves the work queue once acked or terminated.
			stream, err := m.JetStream().Stream(context.Background(), testStream)
			if err != nil {
				t.Fatalf("stream: %v", err)
			}
			waitFor(t, 5*time.Second, func() bool {
				info, err := stream.Info(context.Background())
				return err == nil && info.State.Msgs == 0
			})
			time.Sleep(100 * time.Millisecond) // allow unexpected extra deliveries to show up
			if got := attempts.Load(); got != tt.wantAttempts {
				t.Errorf("attempts = %d, want %d", got, tt.wantAttempts)
			}
		})
	}
}

func TestModule_TraceContextPropagation(t *testing.T) {
	prev := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTextMapPropagator(prev) })

	srv := runServer(t)
	m := newTestModule(t, testConfig(srv.ClientURL()))

	type result struct {
		header  natsgo.Header
		traceID trace.TraceID
	}
	received := make(chan result, 1)
	err := m.RegisterHandler(testStream, testDurable, func(ctx context.Context, msg jetstream.Msg) error {
		received <- result{traceID: trace.SpanContextFromContext(ctx).TraceID(), header: msg.Headers()}
		return nil
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	startModule(t, m)

	traceID := trace.TraceID{0x0a, 0x0b, 0x0c, 0x01}
	parent := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     trace.SpanID{0x01, 0x02},
		TraceFlags: trace.FlagsSampled,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), parent)
	if _, err := m.Publish(ctx, testSubject, []byte("traced"), WithHeader("X-Tenant", "acme")); err != nil {
		t.Fatalf("publish: %v", err)
	}

	select {
	case got := <-received:
		if got.traceID != traceID {
			t.Errorf("trace id = %s, want %s", got.traceID, traceID)
		}
		if got.header.Get("traceparent") == "" {
			t.Error("traceparent header missing")
		}
		if got.header.Get("X-Tenant") != "acme" {
			t.Error("custom header missing")
		}
		if got.header.Get(jetstream.MsgIDHeader) == "" {
			t.Error("Nats-Msg-Id header missing")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("message not consumed")
	}
}

func TestModule_GracefulStopWaitsForInflight(t *testing.T) {
	srv := runServer(t)
	m := newTestModule(t, testConfig(srv.ClientURL()))

	started := make(chan struct{})
	release := make(chan struct{})
	var finished atomic.Bool
	err := m.RegisterHandler(testStream, testDurable, func(context.Context, jetstream.Msg) error {
		close(started)
		<-release
		finished.Store(true)
		return nil
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	startModule(t, m)

	if _, err := m.Publish(context.Background(), testSubject, []byte("slow")); err != nil {
		t.Fatalf("publish: %v", err)
	}
	<-started

	stopErr := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stopErr <- m.Stop(ctx)
	}()

	time.Sleep(50 * time.Millisecond)
	select {
	case err := <-stopErr:
		t.Fatalf("stop returned before in-flight handler finished: %v", err)
	default:
	}

	close(release)
	if err := <-stopErr; err != nil {
		t.Fatalf("stop: %v", err)
	}
	if !finished.Load() {
		t.Error("handler did not finish")
	}
	if err := m.HealthCheck(context.Background()); err == nil {
		t.Error("expected health check error after stop")
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Errorf("second stop: %v", err)
	}
}

func TestModule_StopTimeoutCancelsHandlers(t *testing.T) {
	srv := runServer(t)
	m := newTestModule(t, testConfig(srv.ClientURL()))

	started := make(chan struct{})
	canceled := make(chan struct{})
	err := m.RegisterHandler(testStream, testDurable, func(ctx context.Context, _ jetstream.Msg) error {
		close(started)
		<-ctx.Done()
		close(canceled)
		return ctx.Err()
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	startModule(t, m)

	if _, err := m.Publish(context.Background(), testSubject, []byte("stuck")); err != nil {
		t.Fatalf("publish: %v", err)
	}
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := m.Stop(ctx); err == nil {
		t.Error("expected stop error when handlers outlive the deadline")
	}
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("handler context not canceled")
	}
}

func TestModule_StartErrors(t *testing.T) {
	if err := NewModule(&config.NATSConfig{}).Start(context.Background()); err == nil {
		t.Error("expected error starting uninitialized module")
	}

	srv := runServer(t)
	m := newTestModule(t, testConfig(srv.ClientURL()))
	if err := m.RegisterHandler(testStream, "missing", func(context.Context, jetstream.Msg) error { return nil }); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := m.Start(context.Background()); err == nil {
		t.Error("expected error for handler without consumer")
	}

	if err := m.RegisterHandler(testStream, testDurable, nil); err == nil {
		t.Error("expected error for nil handler")
	}
}

func TestModule_RegisterHandlerDuplicate(t *testing.T) {
	m := NewModule(&config.NATSConfig{})
	h := func(context.Context, jetstream.Msg) error { return nil }
	if err := m.RegisterHandler(testStream, testDurable, h); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := m.RegisterHandler(testStream, testDurable, h); err == nil {
		t.Error("expected duplicate registration error")
	}
}

func TestPermanent(t *testing.T) {
	if Permanent(nil) != nil {
		t.Error("Permanent(nil) should be nil")
	}
	base := errors.New("bad payload")
	err := Permanent(base)
	if !IsPermanent(err) || !errors.Is(err, base) || err.Error() != base.Error() {
		t.Errorf("unexpected permanent error behavior: %v", err)
	}
	if IsPermanent(base) {
		t.Error("plain error reported as permanent")
	}
}

func TestNakDelay(t *testing.T) {
	m := &Module{settings: settings{nakDelay: time.Second}}
	backoff := jetstream.ConsumerConfig{BackOff: []time.Duration{time.Second, 5 * time.Second}}

	tests := []struct {
		name      string
		cfg       jetstream.ConsumerConfig
		delivered uint64
		want      time.Duration
	}{
		{name: "default", cfg: jetstream.ConsumerConfig{}, delivered: 1, want: time.Second},
		{name: "first backoff", cfg: backoff, delivered: 1, want: time.Second},
		{name: "second backoff", cfg: backoff, delivered: 2, want: 5 * time.Second},
		{name: "clamped to last", cfg: backoff, delivered: 9, want: 5 * time.Second},
		{name: "zero delivered", cfg: backoff, delivered: 0, want: time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := m.nakDelay(tt.cfg, tt.delivered); got != tt.want {
				t.Errorf("nakDelay = %s, want %s", got, tt.want)
			}
		})
	}
}

// subjectMsg is a jetstream.Msg stub that only answers Subject.
type subjectMsg struct {
	jetstream.Msg
	subject string
}

func (m subjectMsg) Subject() string { return m.subject }

func panickingHandler(context.Context, jetstream.Msg) error { panic("boom") }

func TestSafeHandle_PanicLogsStack(t *testing.T) {
	hook := new(logtest.Hook)
	old := logger.Log().ReplaceHooks(make(logrus.LevelHooks))
	logger.Log().AddHook(hook)
	t.Cleanup(func() { logger.Log().ReplaceHooks(old) })

	err := NewModule(&config.NATSConfig{}).safeHandle(context.Background(), panickingHandler,
		subjectMsg{subject: testSubject})
	if !IsPermanent(err) {
		t.Fatalf("expected permanent error, got %v", err)
	}

	if strings.Contains(err.Error(), "boom") {
		t.Errorf("panic value leaked into the Term reason: %v", err)
	}

	var found bool
	for _, e := range hook.AllEntries() {
		if strings.Contains(e.Message, "boom") {
			t.Errorf("panic value leaked into the log: %s", e.Message)
		}
		if e.Level == logrus.ErrorLevel && strings.Contains(e.Message, "handler panic (string) on "+testSubject) {
			found = true
			if !strings.Contains(e.Message, "panickingHandler") || !strings.Contains(e.Message, "goroutine") {
				t.Errorf("panic log has no stack trace:\n%s", e.Message)
			}
		}
	}
	if !found {
		t.Fatal("handler panic was not logged")
	}
}

func TestModule_EnsureStreamAndConsumer(t *testing.T) {
	srv := runServer(t)
	cfg := testConfig(srv.ClientURL())
	cfg.Streams, cfg.Consumers = nil, nil

	// Before Init there is no connection.
	unready := NewModule(cfg)
	if err := unready.EnsureStream(context.Background(), config.NATSStreamConfig{Name: "X", Subjects: []string{"x"}}); err == nil {
		t.Error("expected EnsureStream error before Init")
	}
	if err := unready.EnsureConsumer(context.Background(), config.NATSConsumerConfig{Stream: "X", Durable: "x"}); err == nil {
		t.Error("expected EnsureConsumer error before Init")
	}

	m := newTestModule(t, cfg)
	ctx := context.Background()

	// Names built from a service's own (env-prefixed) config keys.
	stream := config.NATSStreamConfig{
		Name:      "STAGING_ORACLE_PHOTO",
		Subjects:  []string{"staging.oracle.photo"},
		Retention: "workqueue",
		Storage:   "memory",
		MaxAge:    "1h",
	}
	consumer := config.NATSConsumerConfig{
		Stream:     stream.Name,
		Durable:    "oracle-photo-worker",
		AckWait:    "5s",
		MaxDeliver: 3,
		Backoff:    []string{"10ms", "20ms"},
	}

	if err := m.EnsureStream(ctx, stream); err != nil {
		t.Fatalf("ensure stream: %v", err)
	}
	if err := m.EnsureStream(ctx, stream); err != nil {
		t.Fatalf("ensure stream is not idempotent: %v", err)
	}
	if err := m.EnsureConsumer(ctx, consumer); err != nil {
		t.Fatalf("ensure consumer: %v", err)
	}

	// Validation matches the config path.
	bad := consumer
	bad.MaxDeliver = 2
	if err := m.EnsureConsumer(ctx, bad); err == nil {
		t.Error("expected max_deliver vs backoff error")
	}
	if err := m.EnsureStream(ctx, config.NATSStreamConfig{Name: "BAD", Subjects: []string{"bad"}, MaxAge: "later"}); err == nil {
		t.Error("expected max_age parse error")
	}

	got := make(chan string, 1)
	err := m.RegisterHandler(stream.Name, consumer.Durable, func(_ context.Context, msg jetstream.Msg) error {
		got <- string(msg.Data())
		return nil
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	startModule(t, m)

	if _, err := m.Publish(ctx, "staging.oracle.photo", []byte(`{"id":"abc"}`)); err != nil {
		t.Fatalf("publish: %v", err)
	}
	select {
	case data := <-got:
		if data != `{"id":"abc"}` {
			t.Errorf("data = %q", data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("message not consumed")
	}

	if err := m.EnsureConsumer(ctx, consumer); err == nil {
		t.Error("expected EnsureConsumer error after Start")
	}
	if err := m.EnsureStream(ctx, stream); err != nil {
		t.Errorf("EnsureStream after Start: %v", err)
	}
}
