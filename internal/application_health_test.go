package internal

import (
	"context"
	"net/http"
	"testing"
	"time"

	"microservice-template/config"
	healthmod "microservice-template/internal/health"
	httpmod "microservice-template/internal/http"
)

// stopRecorder is registered last, so it stops first; it records what the
// health port reported at that moment.
type stopRecorder struct {
	crashingModule
	health        *healthmod.Module
	get           func(path string) int
	readyAtStop   int
	liveAtStop    int
	healthServing bool
}

func (r *stopRecorder) Name() string { return "recorder" }
func (r *stopRecorder) Start(context.Context) error {
	r.failed = make(chan error)
	close(r.failed)
	return nil
}

func (r *stopRecorder) Stop(context.Context) error {
	r.readyAtStop = r.get(healthmod.ReadinessPath)
	r.liveAtStop = r.get(healthmod.LivenessPath)
	r.healthServing = r.health.HealthCheck(context.Background()) == nil
	return nil
}

func TestApp_HealthPortLifecycle(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatal(err)
	}
	app.config.Health = &config.HealthConfig{Enabled: true, Host: "127.0.0.1", Port: 0, ShutdownDelay: "500ms"}
	app.config.HTTP = &config.HTTPConfig{
		Enabled:   true,
		Host:      "127.0.0.1",
		Port:      0,
		Timeout:   "5s",
		MockAuth:  true,
		CORS:      &config.CORSConfig{Enabled: false},
		RateLimit: &config.RateLimitConfig{Enabled: false},
	}
	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	// Registered first: started first, stopped last.
	mods := app.modules.List()
	if mods[0] != app.health {
		t.Fatalf("health module must be registered first, got %s", mods[0].Name())
	}
	var httpModule *httpmod.Module
	for _, m := range mods {
		if hm, ok := m.(*httpmod.Module); ok {
			httpModule = hm
		}
	}

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	get := func(path string) int {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+app.health.Addr().String()+path, http.NoBody)
		resp, err := client.Do(req)
		if err != nil {
			t.Errorf("GET %s: %v", path, err)
			return 0
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	recorder := &stopRecorder{health: app.health, get: get}
	app.modules.Register(recorder)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.serve(ctx) }()

	waitFor(t, "health port listening", func() bool { return app.health.Addr() != nil })
	waitFor(t, "/ready 200", func() bool { return get(healthmod.ReadinessPath) == http.StatusOK })

	// A failing local module fails readiness, not liveness.
	app.modules.Register(&unhealthyModule{})
	if code := get(healthmod.ReadinessPath); code != http.StatusServiceUnavailable {
		t.Fatalf("/ready with a failing module: got %d, want 503", code)
	}
	if code := get(healthmod.LivenessPath); code != http.StatusOK {
		t.Fatalf("/health with a failing module: got %d, want 200", code)
	}

	// Shutdown: /ready goes 503 while the HTTP transport still serves.
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v", err)
	}
	stopped := make(chan error, 1)
	start := time.Now()
	go func() { stopped <- app.Stop() }()

	waitFor(t, "/ready 503 during the shutdown delay", func() bool {
		return get(healthmod.ReadinessPath) == http.StatusServiceUnavailable
	})
	if err := httpModule.HealthCheck(context.Background()); err != nil {
		t.Fatalf("http must still serve while readiness is off: %v", err)
	}

	if err := <-stopped; err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 500*time.Millisecond {
		t.Fatalf("Stop returned after %s, before the 500ms shutdown delay", elapsed)
	}

	// The first module to stop still saw the health port serving: readiness
	// failing, liveness still 200 (the drain must not get the pod killed).
	if !recorder.healthServing {
		t.Fatal("health port must still serve while other modules stop")
	}
	if recorder.readyAtStop != http.StatusServiceUnavailable || recorder.liveAtStop != http.StatusOK {
		t.Fatalf("probes while stopping: ready=%d live=%d, want 503/200", recorder.readyAtStop, recorder.liveAtStop)
	}
	if err := app.health.HealthCheck(context.Background()); err == nil {
		t.Fatal("health port must be stopped after Stop")
	}
}

func TestApp_HealthDisabledByDefault(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatal(err)
	}
	app.config.Health = &config.HealthConfig{Enabled: false, Port: 8081}
	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if app.health != nil {
		t.Fatal("health module must not be registered when disabled")
	}
	for _, m := range app.modules.List() {
		if m.Name() == "health" {
			t.Fatal("health module registered while disabled")
		}
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
