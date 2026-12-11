package metrics

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"microservice-template/config"
	"microservice-template/internal/health"
)

func newTestModule(t *testing.T, cfg *config.MetricsConfig) *Module {
	t.Helper()
	m, err := NewModule(cfg)
	if err != nil {
		t.Fatalf("NewModule: %v", err)
	}
	return m
}

// scrape returns the text exposition of h.
func scrape(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape: got status %d", rec.Code)
	}
	return rec.Body.String()
}

func assertContains(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("scrape output missing %q", w)
		}
	}
}

func TestModule_NilIsNoop(t *testing.T) {
	var m *Module

	if m.Registerer() != nil {
		t.Error("Registerer on nil module should be nil")
	}
	if m.HTTP() != nil || m.GRPCServer() != nil {
		t.Error("instrumentation accessors on nil module should return nil")
	}
	if cm, err := m.GRPCClient("users"); cm != nil || err != nil {
		t.Errorf("GRPCClient on nil module: got %v, %v; want nil, nil", cm, err)
	}
	if err := m.RegisterDBStats("db", &sql.DB{}); err != nil {
		t.Errorf("RegisterDBStats on nil module: %v", err)
	}

	// Nil HTTP metrics must not panic.
	var hm *HTTPMetrics
	hm.Begin()(http.MethodGet, "/x", http.StatusOK)
	hm.Observe(http.MethodGet, "/x", http.StatusOK, time.Millisecond)
}

func TestModule_ScrapeRuntimeAndHTTPMetrics(t *testing.T) {
	m := newTestModule(t, &config.MetricsConfig{})

	m.HTTP().Observe(http.MethodGet, "/api/v1/users", http.StatusOK, 10*time.Millisecond)
	m.HTTP().Observe(http.MethodPost, "/api/v1/users", http.StatusInternalServerError, time.Millisecond)
	m.HTTP().Observe("BREW", UnmatchedRoute, http.StatusNotFound, time.Millisecond)

	body := scrape(t, m.Handler())
	assertContains(t, body,
		"go_goroutines ",
		`http_requests_total{code="200",method="GET",route="/api/v1/users"} 1`,
		`http_requests_total{code="500",method="POST",route="/api/v1/users"} 1`,
		`http_requests_total{code="404",method="OTHER",route="unmatched"} 1`,
		`http_request_errors_total{method="POST",route="/api/v1/users"} 1`,
		`http_request_duration_seconds_bucket{method="GET",route="/api/v1/users",le="0.01"} 1`,
		"http_requests_in_flight 0",
	)
	if strings.Contains(body, `http_request_errors_total{method="GET"`) {
		t.Error("2xx requests must not be counted as errors")
	}
}

func TestModule_RegistererAcceptsCustomCollectors(t *testing.T) {
	m := newTestModule(t, &config.MetricsConfig{})

	consumed := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "nats_messages_consumed_total",
		Help: "Example collector registered by another module.",
	})
	if err := m.Registerer().Register(consumed); err != nil {
		t.Fatalf("register custom collector: %v", err)
	}
	consumed.Add(3)

	assertContains(t, scrape(t, m.Handler()), "nats_messages_consumed_total 3")
}

func TestModule_GRPCClientPerName(t *testing.T) {
	m := newTestModule(t, &config.MetricsConfig{})

	users, err := m.GRPCClient("users")
	if err != nil {
		t.Fatalf("GRPCClient(users): %v", err)
	}
	again, err := m.GRPCClient("users")
	if err != nil || again != users {
		t.Errorf("second GRPCClient(users) = %p, %v; want the same collector %p", again, err, users)
	}
	waitlist, err := m.GRPCClient("waitlist")
	if err != nil {
		t.Fatalf("GRPCClient(waitlist): %v", err)
	}
	if waitlist == users {
		t.Error("different clients must get different collectors")
	}
}

func TestModule_DBStats(t *testing.T) {
	m := newTestModule(t, &config.MetricsConfig{})

	if err := m.RegisterDBStats("postgres", nil); err != nil {
		t.Errorf("RegisterDBStats with nil db: %v", err)
	}

	// sql.OpenDB does not dial until the first query, so this stays hermetic.
	db := sql.OpenDB(fakeConnector{})
	db.SetMaxOpenConns(7)
	t.Cleanup(func() { _ = db.Close() })

	if err := m.RegisterDBStats("postgres", db); err != nil {
		t.Fatalf("RegisterDBStats: %v", err)
	}
	if err := m.RegisterDBStats("postgres", db); err == nil {
		t.Error("registering the same db twice should fail")
	}

	assertContains(t, scrape(t, m.Handler()),
		`go_sql_max_open_connections{db_name="postgres"} 7`,
		`go_sql_open_connections{db_name="postgres"} 0`,
		`go_sql_in_use_connections{db_name="postgres"} 0`,
		`go_sql_idle_connections{db_name="postgres"} 0`,
		`go_sql_wait_count_total{db_name="postgres"} 0`,
		`go_sql_wait_duration_seconds_total{db_name="postgres"} 0`,
		`go_sql_max_idle_closed_total{db_name="postgres"} 0`,
		`go_sql_max_idle_time_closed_total{db_name="postgres"} 0`,
		`go_sql_max_lifetime_closed_total{db_name="postgres"} 0`,
	)
}

// fakeConnector is a driver.Connector that is never dialed.
type fakeConnector struct{}

func (fakeConnector) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("fake connector: not dialable")
}

func (fakeConnector) Driver() driver.Driver { return nil }

func TestModule_InitValidation(t *testing.T) {
	tests := []struct {
		cfg     *config.MetricsConfig
		name    string
		wantErr bool
	}{
		{name: "valid", cfg: &config.MetricsConfig{Host: "127.0.0.1", Port: 9464, Path: "/metrics"}},
		{name: "empty host", cfg: &config.MetricsConfig{Port: 9464, Path: "/metrics"}, wantErr: true},
		{name: "bad port", cfg: &config.MetricsConfig{Host: "127.0.0.1", Port: 70000, Path: "/metrics"}, wantErr: true},
		{name: "relative path", cfg: &config.MetricsConfig{Host: "127.0.0.1", Port: 9464, Path: "metrics"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := newTestModule(t, tt.cfg).Init(context.Background())
			if (err != nil) != tt.wantErr {
				t.Fatalf("Init error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestModule_Lifecycle(t *testing.T) {
	m := newTestModule(t, &config.MetricsConfig{Enabled: true, Host: "127.0.0.1", Port: 0, Path: "/custom"})
	ctx := context.Background()

	if err := m.Stop(ctx); err != nil {
		t.Fatalf("Stop before Start: %v", err)
	}
	if err := m.Start(ctx); err == nil {
		t.Fatal("Start before Init should fail")
	}
	if err := m.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := m.HealthCheck(ctx); err == nil {
		t.Error("HealthCheck before Start should fail")
	}
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := m.HealthCheck(ctx); err != nil {
		t.Errorf("HealthCheck while serving: %v", err)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	get := func(path string) (int, string) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+m.Addr().String()+path, nil)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	code, body := get("/custom")
	if code != http.StatusOK {
		t.Fatalf("GET /custom: got %d", code)
	}
	assertContains(t, body, "go_goroutines ", "promhttp_metric_handler_errors_total")

	if code, _ := get("/metrics"); code != http.StatusNotFound {
		t.Errorf("GET /metrics with custom path: got %d, want 404", code)
	}

	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := m.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	for err := range m.Failed() {
		t.Errorf("unexpected failure after Stop: %v", err)
	}
	if err := m.HealthCheck(ctx); err == nil {
		t.Error("HealthCheck after Stop should fail")
	}
}

func TestModule_StartFailsOnBusyPort(t *testing.T) {
	first := newTestModule(t, &config.MetricsConfig{Host: "127.0.0.1", Port: 0, Path: "/metrics"})
	ctx := context.Background()
	if err := first.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if err := first.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Stop(ctx) })

	tcpAddr, ok := first.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", first.Addr())
	}
	cfg := &config.MetricsConfig{Host: "127.0.0.1", Port: tcpAddr.Port, Path: "/metrics"}

	second := newTestModule(t, cfg)
	if err := second.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if err := second.Start(ctx); err == nil {
		_ = second.Stop(ctx)
		t.Fatal("Start on a busy port should fail")
	}
}

func TestModule_ReadinessExempt(t *testing.T) {
	// Satisfies the health port's opt-out, so a stopped scrape server is
	// reported in /ready without failing it.
	var exempter health.ReadinessExempter = newTestModule(t, &config.MetricsConfig{})
	if !exempter.ReadinessExempt() {
		t.Error("metrics module must be readiness-exempt")
	}
}
