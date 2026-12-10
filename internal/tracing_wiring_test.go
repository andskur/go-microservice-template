package internal

import (
	"testing"

	"go.opentelemetry.io/otel"

	"microservice-template/config"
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
