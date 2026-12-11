package http

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"microservice-template/internal/tracing"
	"microservice-template/pkg/logger"
)

// installRecorder installs a recording global TracerProvider and the W3C
// propagator (what the tracing module does) and restores the globals afterwards.
func installRecorder(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	})
	return rec
}

func TestModule_TracingSpans(t *testing.T) {
	rec := installRecorder(t)
	logger.RegisterContextExtractor(tracing.LogFields)

	var logs bytes.Buffer
	logger.Log().SetOutput(&logs)
	t.Cleanup(func() { logger.Log().SetOutput(os.Stderr) })

	cfg := lifecycleConfig()
	cfg.RateLimit.Enabled = false
	module := NewModule(cfg, &mockService{}, nil)
	module.SetHealthChecker(func(context.Context) map[string]error { return nil })
	module.SetTracing(true, false)
	if err := module.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}

	// Health endpoints are not traced.
	for _, p := range []string{HealthAliasPath, "/api/v1/health"} {
		w := httptest.NewRecorder()
		module.handler.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, p, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", p, w.Code)
		}
	}
	if n := len(rec.Ended()); n != 0 {
		t.Fatalf("health requests must not create spans, got %d", n)
	}

	// Incoming W3C trace context becomes the parent of the server span.
	parentTraceID := "4bf92f3577b34da6a3ce929d0e0e4736"
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/users?email=a@example.com", nil)
	req.Header.Set("traceparent", "00-"+parentTraceID+"-00f067aa0ba902b7-01")
	req.Header.Set("Authorization", "Bearer test")
	module.handler.ServeHTTP(httptest.NewRecorder(), req)

	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	span := spans[0]
	if span.Name() != "GET /api/v1/users" {
		t.Errorf("span name = %q, want route-based name", span.Name())
	}
	if span.SpanKind() != trace.SpanKindServer {
		t.Errorf("span kind = %v", span.SpanKind())
	}
	if got := span.Parent().TraceID().String(); got != parentTraceID || !span.Parent().IsRemote() {
		t.Errorf("parent trace id = %s (remote %v), want %s", got, span.Parent().IsRemote(), parentTraceID)
	}
	var route string
	for _, kv := range span.Attributes() {
		if kv.Key == "http.route" {
			route = kv.Value.AsString()
		}
	}
	if route != "/api/v1/users" {
		t.Errorf("http.route = %q", route)
	}

	// The request log line carries the trace id.
	if !strings.Contains(logs.String(), "trace_id="+parentTraceID) {
		t.Errorf("request log does not contain trace_id: %q", logs.String())
	}
}

func TestModule_TracingDisabled(t *testing.T) {
	rec := installRecorder(t)

	cfg := lifecycleConfig()
	cfg.RateLimit.Enabled = false
	module := NewModule(cfg, &mockService{}, nil)
	if err := module.Init(context.Background()); err != nil {
		t.Fatalf("Init: %v", err)
	}

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/users?email=a@example.com", nil)
	req.Header.Set("Authorization", "Bearer test")
	module.handler.ServeHTTP(httptest.NewRecorder(), req)

	if n := len(rec.Ended()); n != 0 {
		t.Fatalf("tracing disabled: expected no spans, got %d", n)
	}
}
