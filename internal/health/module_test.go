package health

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"microservice-template/config"
	"microservice-template/internal/module"
)

// fakeChecker is a module manager stand-in.
type fakeChecker struct {
	results  map[string]error
	modules  []module.Module
	mu       sync.Mutex
	stopping atomic.Bool
}

func (f *fakeChecker) HealthCheckAll(context.Context) map[string]error {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]error, len(f.results))
	for k, v := range f.results {
		out[k] = v
	}
	return out
}

func (f *fakeChecker) Stopping() bool        { return f.stopping.Load() }
func (f *fakeChecker) List() []module.Module { return f.modules }

// stubModule is a module that may opt out of readiness.
type stubModule struct {
	name   string
	exempt bool
}

func (s *stubModule) Name() string                      { return s.name }
func (s *stubModule) Init(context.Context) error        { return nil }
func (s *stubModule) Start(context.Context) error       { return nil }
func (s *stubModule) Stop(context.Context) error        { return nil }
func (s *stubModule) HealthCheck(context.Context) error { return nil }
func (s *stubModule) ReadinessExempt() bool             { return s.exempt }

func newTestModule(t *testing.T, cfg *config.HealthConfig, checker Checker) *Module {
	t.Helper()
	if cfg == nil {
		cfg = &config.HealthConfig{Enabled: true, Host: "127.0.0.1"}
	}
	m := NewModule(cfg, checker)
	if err := m.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return m
}

func probe(t *testing.T, h http.Handler, method, path string) (int, Response) {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, path, http.NoBody)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var body Response
	if method == http.MethodGet && rec.Code != http.StatusMethodNotAllowed {
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("%s %s: Content-Type %q, want application/json", method, path, ct)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s %s: decode body %q: %v", method, path, rec.Body.String(), err)
		}
	}
	return rec.Code, body
}

func TestProbes_AllHealthy(t *testing.T) {
	checker := &fakeChecker{results: map[string]error{"repository": nil, "http": nil}}
	h := newTestModule(t, nil, checker).Handler()

	code, body := probe(t, h, http.MethodGet, LivenessPath)
	if code != http.StatusOK || body.Status != StatusOK {
		t.Fatalf("/health: got %d %+v, want 200 ok", code, body)
	}

	code, body = probe(t, h, http.MethodGet, ReadinessPath)
	if code != http.StatusOK || body.Status != StatusOK {
		t.Fatalf("/ready: got %d %+v, want 200 ok", code, body)
	}
	if body.Modules["repository"] != StatusOK || body.Modules["http"] != StatusOK {
		t.Fatalf("/ready modules: %+v", body.Modules)
	}
}

func TestProbes_FailingModuleFailsReadinessNotLiveness(t *testing.T) {
	secret := "dial tcp 10.0.0.5:5432: password authentication failed for user svc"
	checker := &fakeChecker{results: map[string]error{"repository": errors.New(secret), "http": nil}}
	m := newTestModule(t, nil, checker)
	h := m.Handler()

	code, _ := probe(t, h, http.MethodGet, LivenessPath)
	if code != http.StatusOK {
		t.Fatalf("/health with a failing module: got %d, want 200", code)
	}

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, ReadinessPath, http.NoBody)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("/ready with a failing module: got %d, want 503", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "password") || strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("/ready body leaks error details: %s", rec.Body.String())
	}

	var body Response
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != StatusFailing || body.Modules["repository"] != StatusFailing || body.Modules["http"] != StatusOK {
		t.Fatalf("/ready body: %+v", body)
	}
}

func TestProbes_StoppingFailsReadinessNotLiveness(t *testing.T) {
	checker := &fakeChecker{results: map[string]error{"http": nil}}
	h := newTestModule(t, nil, checker).Handler()
	checker.stopping.Store(true)

	code, body := probe(t, h, http.MethodGet, ReadinessPath)
	if code != http.StatusServiceUnavailable || body.Status != StatusStopping {
		t.Fatalf("/ready while stopping: got %d %+v, want 503 stopping", code, body)
	}
	// Liveness stays 200 during the drain; it ends when the listener closes.
	code, body = probe(t, h, http.MethodGet, LivenessPath)
	if code != http.StatusOK || body.Status != StatusOK {
		t.Fatalf("/health while stopping: got %d %+v, want 200 ok", code, body)
	}
}

// hangingModule's HealthCheck blocks, ignoring ctx, until release is closed
// (e.g. Redis behind dropped packets).
type hangingModule struct {
	release chan struct{}
	stubModule
}

func (h *hangingModule) HealthCheck(context.Context) error {
	<-h.release
	return nil
}

func TestProbes_HangingExemptModuleDoesNotFailReadiness(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	mgr := module.NewManager()
	mgr.Register(&hangingModule{stubModule: stubModule{name: "redis", exempt: true}, release: release})
	mgr.Register(&stubModule{name: "http"})
	h := newTestModule(t, nil, mgr).Handler()

	start := time.Now()
	code, body := probe(t, h, http.MethodGet, ReadinessPath)
	elapsed := time.Since(start)

	if code != http.StatusOK || body.Modules["redis"] != StatusFailingExempt || body.Modules["http"] != StatusOK {
		t.Fatalf("/ready with a hanging exempt module: got %d %+v, want 200 with redis failing_exempt", code, body)
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("/ready took %s; it must answer well inside a 2s probe timeout", elapsed)
	}
}

func TestProbes_HangingModuleFailsReadinessInTime(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	mgr := module.NewManager()
	mgr.Register(&hangingModule{stubModule: stubModule{name: "repository"}, release: release})
	mgr.Register(&stubModule{name: "http"})
	h := newTestModule(t, nil, mgr).Handler()

	start := time.Now()
	code, body := probe(t, h, http.MethodGet, ReadinessPath)
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("/ready took %s; it must answer well inside a 2s probe timeout", elapsed)
	}
	if code != http.StatusServiceUnavailable || body.Modules["repository"] != StatusFailing || body.Modules["http"] != StatusOK {
		t.Fatalf("/ready with a hanging module: got %d %+v, want 503 with only repository failing", code, body)
	}
}

func TestProbes_ReadinessExemptByConfig(t *testing.T) {
	checker := &fakeChecker{results: map[string]error{"redis": errors.New("connection refused"), "http": nil}}
	cfg := &config.HealthConfig{Host: "127.0.0.1", ReadinessExempt: []string{"redis"}}
	h := newTestModule(t, cfg, checker).Handler()

	code, body := probe(t, h, http.MethodGet, ReadinessPath)
	if code != http.StatusOK || body.Status != StatusOK {
		t.Fatalf("/ready with an exempt failing module: got %d %+v, want 200 ok", code, body)
	}
	if body.Modules["redis"] != StatusFailingExempt {
		t.Fatalf("exempt module status: got %q, want %q", body.Modules["redis"], StatusFailingExempt)
	}

	// A non-exempt failure still fails readiness.
	checker.results["repository"] = errors.New("down")
	if code, _ := probe(t, h, http.MethodGet, ReadinessPath); code != http.StatusServiceUnavailable {
		t.Fatalf("/ready with a non-exempt failing module: got %d, want 503", code)
	}
}

func TestProbes_ReadinessExemptByInterface(t *testing.T) {
	checker := &fakeChecker{
		results: map[string]error{"redis": errors.New("timeout"), "nats": errors.New("timeout")},
		modules: []module.Module{
			&stubModule{name: "redis", exempt: true},
			&stubModule{name: "nats", exempt: false},
		},
	}
	h := newTestModule(t, nil, checker).Handler()

	code, body := probe(t, h, http.MethodGet, ReadinessPath)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("/ready: got %d, want 503 (nats is not exempt)", code)
	}
	if body.Modules["redis"] != StatusFailingExempt || body.Modules["nats"] != StatusFailing {
		t.Fatalf("/ready modules: %+v", body.Modules)
	}

	delete(checker.results, "nats")
	if code, _ := probe(t, h, http.MethodGet, ReadinessPath); code != http.StatusOK {
		t.Fatalf("/ready with only the exempt module failing: got %d, want 200", code)
	}
}

func TestProbes_Methods(t *testing.T) {
	h := newTestModule(t, nil, &fakeChecker{}).Handler()

	if code, _ := probe(t, h, http.MethodHead, ReadinessPath); code != http.StatusOK {
		t.Fatalf("HEAD /ready: got %d, want 200", code)
	}
	if code, _ := probe(t, h, http.MethodPost, LivenessPath); code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /health: got %d, want 405", code)
	}
	if code, _ := probe(t, h, http.MethodHead, "/metrics"); code != http.StatusNotFound {
		t.Fatalf("unknown path: got %d, want 404", code)
	}
}

func TestInit_Validation(t *testing.T) {
	cases := map[string]*config.HealthConfig{
		"bad port":       {Host: "127.0.0.1", Port: 70000},
		"bad delay":      {Host: "127.0.0.1", ShutdownDelay: "soon"},
		"negative delay": {Host: "127.0.0.1", ShutdownDelay: "-1s"},
		"delay too long": {Host: "127.0.0.1", ShutdownDelay: "31s"},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			if err := NewModule(cfg, &fakeChecker{}).Init(context.Background()); err == nil {
				t.Fatal("expected an error")
			}
		})
	}

	if err := NewModule(nil, &fakeChecker{}).Init(context.Background()); err == nil {
		t.Fatal("expected an error for nil config")
	}
	if err := NewModule(&config.HealthConfig{}, nil).Init(context.Background()); err == nil {
		t.Fatal("expected an error for nil checker")
	}
}

func TestInit_ServerTimeouts(t *testing.T) {
	m := newTestModule(t, nil, &fakeChecker{})
	s := m.server
	if s.ReadHeaderTimeout <= 0 || s.ReadTimeout <= 0 || s.WriteTimeout <= 0 || s.IdleTimeout <= 0 {
		t.Fatalf("all server timeouts must be set: %+v", s)
	}
	if s.WriteTimeout <= checkTimeout {
		t.Fatalf("write timeout %s must exceed the check timeout %s", s.WriteTimeout, checkTimeout)
	}
}

func TestStartServeStop(t *testing.T) {
	cfg := &config.HealthConfig{Host: "127.0.0.1", Port: 0, ShutdownDelay: "3s"}
	m := newTestModule(t, cfg, &fakeChecker{})

	if m.ShutdownDelay() != 0 {
		t.Fatal("ShutdownDelay must be zero before the server serves")
	}
	if err := m.HealthCheck(context.Background()); err == nil {
		t.Fatal("HealthCheck must fail before Start")
	}

	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if m.ShutdownDelay() != 3*time.Second {
		t.Fatalf("ShutdownDelay: got %s, want 3s", m.ShutdownDelay())
	}
	if err := m.HealthCheck(context.Background()); err != nil {
		t.Fatalf("HealthCheck after Start: %v", err)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+m.Addr().String()+ReadinessPath, http.NoBody)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /ready: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ready: got %d, want 200", resp.StatusCode)
	}

	if err := m.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, ok := <-m.Failed(); ok {
		t.Fatal("Failed must close without an error after a normal Stop")
	}
}

func TestStopBeforeStart(t *testing.T) {
	m := NewModule(&config.HealthConfig{}, &fakeChecker{})
	if err := m.Stop(context.Background()); err != nil {
		t.Fatalf("Stop before Init/Start: %v", err)
	}
	if err := m.Start(context.Background()); err == nil {
		t.Fatal("Start before Init must fail")
	}
}
