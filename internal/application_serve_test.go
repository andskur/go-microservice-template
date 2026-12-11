package internal

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"microservice-template/config"
	httpmod "microservice-template/internal/http"
	"microservice-template/internal/metrics"
	"microservice-template/internal/module"
)

// crashingModule simulates a server whose background goroutine dies after Start.
type crashingModule struct {
	failed chan error
}

func (m *crashingModule) Name() string                      { return "crasher" }
func (m *crashingModule) Init(context.Context) error        { return nil }
func (m *crashingModule) Stop(context.Context) error        { return nil }
func (m *crashingModule) HealthCheck(context.Context) error { return nil }
func (m *crashingModule) Failed() <-chan error              { return m.failed }
func (m *crashingModule) Start(context.Context) error {
	m.failed = make(chan error, 1)
	go func() {
		defer close(m.failed)
		m.failed <- errors.New("accept: too many open files")
	}()
	return nil
}

func TestApp_ServeReturnsErrorWhenModuleFails(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatal(err)
	}
	app.modules.Register(&crashingModule{})

	done := make(chan error, 1)
	go func() { done <- app.serve(context.Background()) }()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected serve to return the module failure")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after a module failure")
	}
}

func TestApp_HTTPHealthReflectsModules(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatal(err)
	}
	app.config.HTTP = localHTTPConfig()
	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = app.Stop()
	})

	httpAddr := waitForAddr(t, app, httpAddrOf)

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	status := func(path string) int {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+httpAddr.String()+path, nil)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	for _, p := range []string{"/health", "/api/v1/health"} {
		if code := status(p); code != http.StatusOK {
			t.Fatalf("GET %s: got %d, want 200", p, code)
		}
	}

	// A failing module makes the HTTP health endpoints report 503.
	app.modules.Register(&unhealthyModule{})
	for _, p := range []string{"/health", "/api/v1/health"} {
		if code := status(p); code != http.StatusServiceUnavailable {
			t.Fatalf("GET %s with unhealthy module: got %d, want 503", p, code)
		}
	}
}

type unhealthyModule struct{ crashingModule }

func (m *unhealthyModule) Name() string                      { return "db" }
func (m *unhealthyModule) HealthCheck(context.Context) error { return errors.New("connection refused") }

func TestApp_MetricsInstrumentHTTPRoutes(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatal(err)
	}
	app.config.Metrics = &config.MetricsConfig{Enabled: true, Host: "127.0.0.1", Port: 0, Path: "/metrics"}
	app.config.HTTP = localHTTPConfig()
	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = app.Stop()
	})

	httpAddr := waitForAddr(t, app, httpAddrOf)
	metricsAddr := waitForAddr(t, app, metricsAddrOf)

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	get := func(url string) string {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", url, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}

	for _, p := range []string{"/health", "/api/v1/health", "/api/v1/users?email=a@example.com", "/no/such/42"} {
		get("http://" + httpAddr.String() + p)
	}

	body := get("http://" + metricsAddr.String() + "/metrics")
	for _, want := range []string{
		`http_requests_total{code="200",method="GET",route="/health"} 1`,
		`http_requests_total{code="200",method="GET",route="/api/v1/health"} 1`,
		`route="/api/v1/users"`,
		`http_requests_total{code="404",method="GET",route="unmatched"} 1`,
		"go_goroutines ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output missing %q", want)
		}
	}
	if strings.Contains(body, "a@example.com") || strings.Contains(body, "/no/such/42") {
		t.Error("raw request paths or query values leaked into metric labels")
	}
	// The metrics endpoint is not served on the public HTTP port.
	if strings.Contains(get("http://"+httpAddr.String()+"/metrics"), "go_goroutines") {
		t.Error("metrics must not be exposed on the public HTTP port")
	}
}

// localHTTPConfig is an HTTP module config on a random local port with auth
// mocked and CORS/rate limiting off.
func localHTTPConfig() *config.HTTPConfig {
	return &config.HTTPConfig{
		Enabled:   true,
		Host:      "127.0.0.1",
		Port:      0,
		Timeout:   "5s",
		MockAuth:  true,
		CORS:      &config.CORSConfig{Enabled: false},
		RateLimit: &config.RateLimitConfig{Enabled: false},
	}
}

// httpAddrOf returns the listen address of the HTTP module (nil for others).
func httpAddrOf(m module.Module) net.Addr {
	if hm, ok := m.(*httpmod.Module); ok {
		return hm.Addr()
	}
	return nil
}

// metricsAddrOf returns the listen address of the metrics module (nil for others).
func metricsAddrOf(m module.Module) net.Addr {
	if mm, ok := m.(*metrics.Module); ok {
		return mm.Addr()
	}
	return nil
}

// waitForAddr polls the registered modules until addrOf returns a listen address.
func waitForAddr(t *testing.T, app *App, addrOf func(module.Module) net.Addr) net.Addr {
	t.Helper()
	var addr net.Addr
	waitFor(t, "module listening", func() bool {
		for _, m := range app.modules.List() {
			if addr = addrOf(m); addr != nil {
				return true
			}
		}
		return false
	})
	return addr
}
