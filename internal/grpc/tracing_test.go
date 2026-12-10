package grpc

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"

	"microservice-template/config"
	"microservice-template/internal/tracing"
	"microservice-template/pkg/logger"
	"microservice-template/pkg/userservice"
)

func TestServer_TracingPropagation(t *testing.T) {
	// Install a recording provider + W3C propagator (what the tracing module does).
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	})
	logger.RegisterContextExtractor(tracing.LogFields)

	var logs bytes.Buffer
	logger.Log().SetOutput(&logs)
	t.Cleanup(func() { logger.Log().SetOutput(os.Stderr) })

	mod := NewModule(&config.GRPCConfig{Host: "127.0.0.1", Port: 0, Timeout: "5s",
		MaxSendMsgSize: 1 << 20, MaxRecvMsgSize: 1 << 20}, nil)
	mod.SetTracing(true)
	ctx := context.Background()
	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := mod.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = mod.Stop(context.Background()) })
	addr := mod.server.listener.Addr().String()

	// Client with the same stats handler the grpc client module uses.
	client, err := userservice.New(addr, 5*time.Second, keepalive.ClientParameters{Time: 10 * time.Second},
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	parentCtx, parent := tp.Tracer("test").Start(ctx, "caller")
	_, _ = client.UserByEmail(parentCtx, "") // InvalidArgument; the span is what matters
	parent.End()

	var clientSpan, serverSpan sdktrace.ReadOnlySpan
	for _, s := range rec.Ended() {
		switch s.SpanKind() {
		case trace.SpanKindClient:
			clientSpan = s
		case trace.SpanKindServer:
			serverSpan = s
		case trace.SpanKindUnspecified, trace.SpanKindInternal, trace.SpanKindProducer, trace.SpanKindConsumer:
		}
	}
	if clientSpan == nil || serverSpan == nil {
		t.Fatalf("expected client and server spans, got %d spans", len(rec.Ended()))
	}
	if serverSpan.Name() != "userservice.UserService/GetUserByEmail" {
		t.Errorf("server span name = %q", serverSpan.Name())
	}
	if clientSpan.Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Errorf("client span is not a child of the caller span")
	}
	if serverSpan.Parent().SpanID() != clientSpan.SpanContext().SpanID() || !serverSpan.Parent().IsRemote() {
		t.Errorf("server span parent = %v, want remote client span %v", serverSpan.Parent(), clientSpan.SpanContext())
	}
	want := "trace_id=" + parent.SpanContext().TraceID().String()
	if !strings.Contains(logs.String(), want) {
		t.Errorf("grpc request log does not contain %q: %q", want, logs.String())
	}

	// Health checks are not traced on the server.
	before := len(rec.Ended())
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := grpc_health_v1.NewHealthClient(conn).Check(ctx, &grpc_health_v1.HealthCheckRequest{}); err != nil {
		t.Fatalf("health check: %v", err)
	}
	if got := len(rec.Ended()); got != before {
		t.Errorf("health check created %d server span(s)", got-before)
	}
}
