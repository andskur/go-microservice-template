package internal

import (
	"context"
	"net/http"
	"testing"
	"time"

	"go.opentelemetry.io/otel"

	"microservice-template/config"
	healthmod "microservice-template/internal/health"
)

func TestApp_RegisterTracing(t *testing.T) {
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	})

	tests := []struct {
		cfg       *config.TracingConfig
		name      string
		wantFirst bool
		wantErr   bool
	}{
		{name: "nil config"},
		{name: "disabled", cfg: &config.TracingConfig{Enabled: false}},
		{name: "enabled", wantFirst: true, cfg: &config.TracingConfig{
			Enabled: true, Endpoint: "127.0.0.1:4317", Protocol: "grpc", Insecure: true, SampleRatio: 1,
		}},
		{name: "invalid", wantErr: true, cfg: &config.TracingConfig{
			Enabled: true, Endpoint: "127.0.0.1:4317", Protocol: "grpc", SampleRatio: 3,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, err := NewApplication()
			if err != nil {
				t.Fatalf("new app: %v", err)
			}
			app.config.Tracing = tt.cfg
			t.Cleanup(func() { _ = app.Stop() })

			err = app.Init()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Init() err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			first := app.Modules().List()[0].Name()
			if (first == "tracing") != tt.wantFirst {
				t.Fatalf("first module = %q, wantFirst tracing %v", first, tt.wantFirst)
			}
		})
	}
}

// With the health port enabled, tracing is registered right after it (health
// stops last, tracing flushes after the transports), and an unreachable
// collector does not fail /ready.
func TestApp_TracingWithHealthPort(t *testing.T) {
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	})

	app, err := NewApplication()
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	app.config.Health = &config.HealthConfig{Enabled: true, Host: "127.0.0.1", Port: 0}
	// Port 1 on loopback: nothing listens there, so exports would fail.
	app.config.Tracing = &config.TracingConfig{
		Enabled: true, Endpoint: "127.0.0.1:1", Protocol: "grpc", Insecure: true, SampleRatio: 1,
	}
	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = app.Stop() })

	mods := app.Modules().List()
	if len(mods) < 2 || mods[0].Name() != "health" || mods[1].Name() != "tracing" {
		names := make([]string, 0, len(mods))
		for _, m := range mods {
			names = append(names, m.Name())
		}
		t.Fatalf("module order = %v, want [health tracing ...]", names)
	}

	if err := app.Modules().StartAll(context.Background()); err != nil {
		t.Fatalf("StartAll: %v", err)
	}
	waitFor(t, "health port listening", func() bool { return app.health.Addr() != nil })

	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		"http://"+app.health.Addr().String()+healthmod.ReadinessPath, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /ready: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/ready with an unreachable collector: got %d, want 200", resp.StatusCode)
	}
}
