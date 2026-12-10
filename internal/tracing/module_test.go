package tracing

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"microservice-template/config"
	"microservice-template/pkg/logger"
)

func validConfig() *config.TracingConfig {
	return &config.TracingConfig{
		Enabled:     true,
		Endpoint:    "127.0.0.1:4317",
		Protocol:    ProtocolGRPC,
		Insecure:    true,
		SampleRatio: 1,
	}
}

// keepExporter keeps recorded spans on Shutdown (InMemoryExporter clears them).
type keepExporter struct {
	*tracetest.InMemoryExporter
}

func (keepExporter) Shutdown(context.Context) error { return nil }

// restoreGlobals resets the otel globals changed by Init after the test.
func restoreGlobals(t *testing.T) {
	t.Helper()
	tp := otel.GetTracerProvider()
	prop := otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(tp)
		otel.SetTextMapPropagator(prop)
	})
}

func TestValidate(t *testing.T) {
	tests := []struct {
		mutate  func(c *config.TracingConfig)
		name    string
		wantErr bool
	}{
		{name: "valid grpc", mutate: func(*config.TracingConfig) {}},
		{name: "valid http upper", mutate: func(c *config.TracingConfig) { c.Protocol = "HTTP" }},
		{name: "ratio zero", mutate: func(c *config.TracingConfig) { c.SampleRatio = 0 }},
		{name: "empty endpoint", mutate: func(c *config.TracingConfig) { c.Endpoint = " " }, wantErr: true},
		{name: "ratio too big", mutate: func(c *config.TracingConfig) { c.SampleRatio = 1.5 }, wantErr: true},
		{name: "ratio negative", mutate: func(c *config.TracingConfig) { c.SampleRatio = -0.1 }, wantErr: true},
		{name: "bad protocol", mutate: func(c *config.TracingConfig) { c.Protocol = "udp" }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			tt.mutate(cfg)
			if err := validate(cfg); (err != nil) != tt.wantErr {
				t.Fatalf("validate() err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
	if err := validate(nil); err == nil {
		t.Fatal("validate(nil) expected error")
	}
}

func TestModule_Lifecycle(t *testing.T) {
	restoreGlobals(t)

	exporter := keepExporter{tracetest.NewInMemoryExporter()}
	m := NewModule(validConfig(), "svc", "v1.2.3", "test")
	m.exporter = exporter
	ctx := context.Background()

	if m.Name() != "tracing" {
		t.Fatalf("Name() = %q", m.Name())
	}
	if err := m.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := m.Init(ctx); err != nil {
		t.Fatalf("second Init should be a no-op: %v", err)
	}
	if otel.GetTracerProvider() != trace.TracerProvider(m.provider) {
		t.Fatalf("global TracerProvider was not installed")
	}
	fields := otel.GetTextMapPropagator().Fields()
	for _, want := range []string{"traceparent", "baggage"} {
		if !slices.Contains(fields, want) {
			t.Errorf("propagator fields %v missing %q", fields, want)
		}
	}
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := m.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}

	_, span := otel.Tracer("test").Start(ctx, "op")
	span.End()

	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := m.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := m.Stop(stopCtx); err != nil {
		t.Fatalf("second Stop should be a no-op: %v", err)
	}

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("expected 1 flushed span, got %d", len(spans))
	}
	attrs := map[string]string{}
	for _, kv := range spans[0].Resource.Attributes() {
		attrs[string(kv.Key)] = kv.Value.String()
	}
	for k, v := range map[string]string{
		"service.name": "svc", "service.version": "v1.2.3", "deployment.environment.name": "test",
	} {
		if attrs[k] != v {
			t.Errorf("resource %s = %q, want %q", k, attrs[k], v)
		}
	}
}

func TestModule_InitInvalidConfig(t *testing.T) {
	cfg := validConfig()
	cfg.SampleRatio = 2
	if err := NewModule(cfg, "svc", "v1", "test").Init(context.Background()); err == nil {
		t.Fatal("expected error for invalid sample ratio")
	}
}

// TestModule_RealExporters checks both OTLP transports can be built and shut
// down without a collector (exporters connect lazily; nothing is exported).
func TestModule_RealExporters(t *testing.T) {
	for _, proto := range []string{ProtocolGRPC, ProtocolHTTP} {
		t.Run(proto, func(t *testing.T) {
			restoreGlobals(t)
			cfg := validConfig()
			cfg.Protocol = proto
			m := NewModule(cfg, "svc", "v1", "test")
			if err := m.Init(context.Background()); err != nil {
				t.Fatalf("Init: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := m.Stop(ctx); err != nil {
				t.Fatalf("Stop: %v", err)
			}
		})
	}
}

func TestLogFields(t *testing.T) {
	if got := LogFields(context.Background()); got != nil {
		t.Fatalf("expected no fields without a span, got %v", got)
	}

	tp := sdktrace.NewTracerProvider()
	ctx, span := tp.Tracer("test").Start(context.Background(), "op")
	defer span.End()

	got := LogFields(ctx)
	if got[FieldTraceID] != span.SpanContext().TraceID().String() {
		t.Errorf("trace_id = %v", got[FieldTraceID])
	}
	if got[FieldSpanID] != span.SpanContext().SpanID().String() {
		t.Errorf("span_id = %v", got[FieldSpanID])
	}
}

func TestInitAddsTraceIDToLogs(t *testing.T) {
	restoreGlobals(t)
	m := NewModule(validConfig(), "svc", "v1", "test")
	m.exporter = tracetest.NewInMemoryExporter()
	if err := m.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	var buf bytes.Buffer
	logger.Log().SetOutput(&buf)
	t.Cleanup(func() { logger.Log().SetOutput(os.Stderr) })

	ctx, span := otel.Tracer("test").Start(context.Background(), "op")
	logger.FromContext(ctx).Info("inside span")
	span.End()

	want := "trace_id=" + span.SpanContext().TraceID().String()
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("log line %q does not contain %q", buf.String(), want)
	}
	if !strings.Contains(buf.String(), "span_id=") {
		t.Fatalf("log line %q does not contain span_id", buf.String())
	}
}

func TestPropagatorRoundTrip(t *testing.T) {
	restoreGlobals(t)
	m := NewModule(validConfig(), "svc", "v1", "test")
	m.exporter = tracetest.NewInMemoryExporter()
	if err := m.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	ctx, span := otel.Tracer("test").Start(context.Background(), "producer")
	defer span.End()

	// Any carrier (HTTP headers, NATS headers, ...) works through the global propagator.
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	extracted := trace.SpanContextFromContext(otel.GetTextMapPropagator().Extract(context.Background(), carrier))
	if extracted.TraceID() != span.SpanContext().TraceID() || !extracted.IsRemote() {
		t.Fatalf("extracted span context %v does not match %v", extracted, span.SpanContext())
	}
}
