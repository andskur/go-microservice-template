package sentry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	sentrygo "github.com/getsentry/sentry-go"

	"microservice-template/config"
	"microservice-template/internal/reporter"
)

const testDSN = "https://public@sentry.example.com/1"

// fakeTransport records events instead of sending them over the network.
type fakeTransport struct {
	events      []*sentrygo.Event
	mu          sync.Mutex
	flushCalls  int
	flushResult bool
	closed      bool
}

func (t *fakeTransport) Configure(sentrygo.ClientOptions) {}

func (t *fakeTransport) SendEvent(event *sentrygo.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.events = append(t.events, event)
}

func (t *fakeTransport) Flush(time.Duration) bool {
	return t.FlushWithContext(context.Background())
}

func (t *fakeTransport) FlushWithContext(context.Context) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.flushCalls++
	return t.flushResult
}

func (t *fakeTransport) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
}

func (t *fakeTransport) Events() []*sentrygo.Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]*sentrygo.Event(nil), t.events...)
}

func validConfig() *config.SentryConfig {
	return &config.SentryConfig{Enabled: true, DSN: testDSN, SampleRate: 1}
}

// newTestModule returns an initialized module using a fake transport.
func newTestModule(t *testing.T, cfg *config.SentryConfig, opts ...Option) (*Module, *fakeTransport) {
	t.Helper()

	transport := &fakeTransport{flushResult: true}
	m := NewModule(cfg, "staging", "v1.2.3", opts...)
	m.transport = transport

	if err := m.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	return m, transport
}

func TestInitValidation(t *testing.T) {
	tests := []struct {
		cfg     *config.SentryConfig
		name    string
		wantErr string
	}{
		{name: "valid", cfg: validConfig()},
		{name: "nil config", cfg: nil, wantErr: "config is required"},
		{name: "missing dsn", cfg: &config.SentryConfig{SampleRate: 1}, wantErr: "sentry.dsn is required"},
		{name: "invalid dsn", cfg: &config.SentryConfig{DSN: "::bad", SampleRate: 1}, wantErr: "create sentry client"},
		{name: "zero sample rate", cfg: &config.SentryConfig{DSN: testDSN}, wantErr: "sentry.sample_rate"},
		{name: "sample rate > 1", cfg: &config.SentryConfig{DSN: testDSN, SampleRate: 1.5}, wantErr: "sentry.sample_rate"},
		{
			name:    "negative traces sample rate",
			cfg:     &config.SentryConfig{DSN: testDSN, SampleRate: 1, TracesSampleRate: -0.1},
			wantErr: "sentry.traces_sample_rate",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewModule(tt.cfg, "prod", "v0.0.0")
			m.transport = &fakeTransport{flushResult: true}

			err := m.Init(context.Background())
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				_ = m.Stop(context.Background())
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestEnvironment(t *testing.T) {
	tests := []struct {
		name   string
		cfgEnv string
		want   string
	}{
		{name: "falls back to app env", cfgEnv: "", want: "staging"},
		{name: "explicit environment", cfgEnv: "eu-staging", want: "eu-staging"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			cfg.Environment = tt.cfgEnv
			m, transport := newTestModule(t, cfg)

			m.CaptureException(context.Background(), errors.New("boom"))

			events := transport.Events()
			if len(events) != 1 {
				t.Fatalf("expected 1 event, got %d", len(events))
			}
			if events[0].Environment != tt.want {
				t.Fatalf("environment = %q, want %q", events[0].Environment, tt.want)
			}
			if events[0].Release != "v1.2.3" {
				t.Fatalf("release = %q, want v1.2.3", events[0].Release)
			}
		})
	}
}

func TestCaptureException(t *testing.T) {
	m, transport := newTestModule(t, validConfig())

	ctx := reporter.WithScope(context.Background())
	reporter.SetUserID(ctx, "user-42")
	reporter.SetTag(ctx, "transport", "http")

	m.CaptureException(ctx, errors.New("database unavailable"))
	m.CaptureException(ctx, nil) // ignored

	events := transport.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	ev := events[0]
	if len(ev.Exception) == 0 || ev.Exception[len(ev.Exception)-1].Value != "database unavailable" {
		t.Fatalf("unexpected exception: %+v", ev.Exception)
	}
	if ev.User.ID != "user-42" {
		t.Fatalf("user id = %q, want user-42", ev.User.ID)
	}
	if ev.Tags["transport"] != "http" {
		t.Fatalf("transport tag = %q, want http", ev.Tags["transport"])
	}

	// The per-event scope must not leak into later events.
	m.CaptureException(context.Background(), errors.New("second"))
	if got := transport.Events()[1].User.ID; got != "" {
		t.Fatalf("user leaked into a later event: %q", got)
	}
}

func TestRecover(t *testing.T) {
	m, transport := newTestModule(t, validConfig())

	func() {
		defer func() {
			if r := recover(); r != nil {
				m.Recover(context.Background(), r)
			}
		}()
		panic("handler exploded")
	}()
	m.Recover(context.Background(), nil) // ignored

	events := transport.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Level != sentrygo.LevelFatal {
		t.Fatalf("level = %q, want fatal", events[0].Level)
	}
	if !strings.Contains(events[0].Message, "handler exploded") {
		t.Fatalf("panic value missing from event: %+v", events[0])
	}
}

func TestPIIScrubbed(t *testing.T) {
	m, transport := newTestModule(t, validConfig())

	// Simulate an integration attaching a full request to the scope.
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/api/v1/users?email=jane@example.com", strings.NewReader(`{"password":"x"}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Cookie", "session=abc")
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	m.hub.Load().Scope().SetRequest(req)
	m.hub.Load().Scope().SetUser(sentrygo.User{ID: "u1", Email: "jane@example.com", IPAddress: "203.0.113.7"})

	m.CaptureException(context.Background(), errors.New("boom"))

	events := transport.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	ev := events[0]
	if !reflect.DeepEqual(ev.User, sentrygo.User{ID: "u1"}) {
		t.Fatalf("user not reduced to id: %+v", ev.User)
	}
	if r := ev.Request; r != nil {
		if r.Data != "" || r.Cookies != "" || r.QueryString != "" || len(r.Headers) != 0 || len(r.Env) != 0 {
			t.Fatalf("request not scrubbed: %+v", r)
		}
		if strings.Contains(r.URL, "jane") {
			t.Fatalf("url leaks PII: %s", r.URL)
		}
	}
}

func TestScrubEvent(t *testing.T) {
	ev := &sentrygo.Event{
		Request: &sentrygo.Request{
			URL:         "https://svc/api",
			Method:      http.MethodGet,
			Data:        "body",
			QueryString: "email=a@b.c",
			Cookies:     "session=1",
			Headers:     map[string]string{"Authorization": "Bearer x"},
			Env:         map[string]string{"REMOTE_ADDR": "1.2.3.4"},
		},
		User: sentrygo.User{ID: "id", Email: "a@b.c", Username: "a", Name: "A", IPAddress: "1.2.3.4"},
	}

	ev.Request.URL = "https://user:pass@svc/api?email=a@b.c#frag"
	ev.Breadcrumbs = []*sentrygo.Breadcrumb{{Message: "log line with a@b.c"}}

	got := scrubEvent(ev, nil)

	want := sentrygo.Request{URL: "https://svc/api", Method: http.MethodGet}
	if got.Request.URL != want.URL || got.Request.Method != want.Method || got.Request.Data != "" ||
		got.Request.QueryString != "" || got.Request.Cookies != "" || got.Request.Headers != nil || got.Request.Env != nil {
		t.Fatalf("request not scrubbed: %+v", got.Request)
	}
	if !reflect.DeepEqual(got.User, sentrygo.User{ID: "id"}) {
		t.Fatalf("user not reduced to id: %+v", got.User)
	}
	if got.Breadcrumbs != nil {
		t.Fatalf("breadcrumbs not dropped: %+v", got.Breadcrumbs)
	}
	if scrubEvent(nil, nil) != nil {
		t.Fatalf("expected nil for nil event")
	}
}

func TestStopFlushes(t *testing.T) {
	tests := []struct {
		name        string
		flushResult bool
		wantErr     bool
	}{
		{name: "flushed", flushResult: true},
		{name: "flush timeout", flushResult: false, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, transport := newTestModule(t, validConfig())
			transport.flushResult = tt.flushResult

			m.CaptureException(context.Background(), errors.New("boom"))

			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()

			err := m.Stop(ctx)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Stop error = %v, wantErr %v", err, tt.wantErr)
			}
			if transport.flushCalls == 0 {
				t.Fatalf("expected Stop to flush the transport")
			}
			if !transport.closed {
				t.Fatalf("expected Stop to close the transport")
			}

			// Idempotent; reporting after Stop is a no-op.
			if err := m.Stop(ctx); err != nil {
				t.Fatalf("second Stop: %v", err)
			}
			m.CaptureException(context.Background(), errors.New("after stop"))
			if len(transport.Events()) != 1 {
				t.Fatalf("expected no events after Stop")
			}
			if err := m.HealthCheck(ctx); err == nil {
				t.Fatalf("expected HealthCheck error after Stop")
			}
		})
	}
}

func TestLifecycle(t *testing.T) {
	m := NewModule(validConfig(), "prod", "v1.0.0")
	m.transport = &fakeTransport{flushResult: true}
	ctx := context.Background()

	if m.Name() != "sentry" {
		t.Fatalf("unexpected name %q", m.Name())
	}
	if err := m.HealthCheck(ctx); err == nil {
		t.Fatalf("expected HealthCheck error before Init")
	}
	// Reporting before Init must not panic.
	m.CaptureException(ctx, errors.New("early"))
	m.Recover(ctx, "early")

	if err := m.Stop(ctx); err != nil {
		t.Fatalf("Stop before Init: %v", err)
	}
	for range 2 { // Init is idempotent
		if err := m.Init(ctx); err != nil {
			t.Fatalf("Init: %v", err)
		}
	}
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := m.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	if err := m.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}
