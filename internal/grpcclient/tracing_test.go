package grpcclient

import (
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"

	proto "microservice-template/api/proto/userservice"
	"microservice-template/config"
)

// countingHandler is a stats.Handler that counts the RPCs it sees.
type countingHandler struct {
	rpcs atomic.Int32
}

func (h *countingHandler) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context {
	h.rpcs.Add(1)
	return ctx
}
func (h *countingHandler) HandleRPC(context.Context, stats.RPCStats) {}
func (h *countingHandler) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context {
	return ctx
}
func (h *countingHandler) HandleConn(context.Context, stats.ConnStats) {}

func TestDialOptions_StatsHandler(t *testing.T) {
	addr := startHealthServer(t)

	base, err := dialOptions(testConfig(addr), nil)
	if err != nil {
		t.Fatalf("dialOptions(nil): %v", err)
	}
	h := &countingHandler{}
	withHandler, err := dialOptions(testConfig(addr), h)
	if err != nil {
		t.Fatalf("dialOptions(handler): %v", err)
	}
	if len(withHandler) != len(base)+1 {
		t.Fatalf("expected exactly one extra option for the stats handler, got %d vs %d",
			len(withHandler), len(base))
	}

	// The extra option is the handler: an RPC on the connection goes through it.
	conn, err := grpc.NewClient(addr, withHandler...)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := healthpb.NewHealthClient(conn).Check(context.Background(), &healthpb.HealthCheckRequest{}); err != nil {
		t.Fatalf("health check: %v", err)
	}
	if got := h.rpcs.Load(); got != 1 {
		t.Fatalf("stats handler saw %d RPCs, want 1", got)
	}
}

func TestModule_SetTracing(t *testing.T) {
	mod := NewModule("users", testConfig("localhost:19090"))
	if mod.statsHandler != nil {
		t.Fatal("stats handler set by default; tracing must be off by default")
	}
	mod.SetTracing(true)
	if mod.statsHandler == nil {
		t.Fatal("SetTracing(true) did not set the stats handler")
	}
	mod.SetTracing(false)
	if mod.statsHandler != nil {
		t.Fatal("SetTracing(false) left the stats handler set")
	}
}

// stubUserService returns NotFound with user input in the message and records
// the span context it sees.
type stubUserService struct {
	proto.UnimplementedUserServiceServer
	seen chan trace.SpanContext
}

func (s *stubUserService) GetUserByEmail(ctx context.Context, req *proto.EmailRequest) (*proto.User, error) {
	s.seen <- trace.SpanContextFromContext(ctx)
	return nil, status.Errorf(codes.NotFound, "no user %s", req.GetEmail())
}

// tracedPeer is a local UserService server instrumented with otelgrpc, plus
// a recording TracerProvider installed globally for the test.
type tracedPeer struct {
	tp   *sdktrace.TracerProvider
	rec  *tracetest.SpanRecorder
	stub *stubUserService
	addr string
}

func startTracedPeer(t *testing.T) *tracedPeer {
	t.Helper()
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	})

	lis, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	stub := &stubUserService{seen: make(chan trace.SpanContext, 1)}
	srv := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()))
	proto.RegisterUserServiceServer(srv, stub)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	return &tracedPeer{tp: tp, rec: rec, stub: stub, addr: lis.Addr().String()}
}

// initClients creates and initializes two named clients pointing at addr.
func initClients(t *testing.T, addr string, tracingEnabled bool) *Clients {
	t.Helper()
	clients := NewClients(map[string]*config.GRPCClientConfig{
		"users":    testConfig(addr),
		"waitlist": testConfig(addr),
	})
	for _, mod := range clients.Modules() {
		mod.SetTracing(tracingEnabled)
		if err := mod.Init(context.Background()); err != nil {
			t.Fatalf("Init %s: %v", mod.Name(), err)
		}
		t.Cleanup(func() { _ = mod.Stop(context.Background()) })
	}
	return clients
}

// clientSpans returns the ended client-kind spans.
func clientSpans(rec *tracetest.SpanRecorder) []sdktrace.ReadOnlySpan {
	var spans []sdktrace.ReadOnlySpan
	for _, s := range rec.Ended() {
		if s.SpanKind() == trace.SpanKindClient {
			spans = append(spans, s)
		}
	}
	return spans
}

// checkTracedCall calls the peer through the named client inside a parent span
// and checks propagation and client spans against tracingEnabled.
func checkTracedCall(t *testing.T, peer *tracedPeer, clients *Clients, name string, tracingEnabled bool) {
	t.Helper()
	peer.rec.Reset()
	users, err := Client(clients, name, proto.NewUserServiceClient)
	if err != nil {
		t.Fatalf("client %s: %v", name, err)
	}

	parentCtx, parent := peer.tp.Tracer("test").Start(context.Background(), "handler")
	_, err = users.GetUserByEmail(parentCtx, &proto.EmailRequest{Email: "a@example.com"})
	parent.End()
	if status.Code(err) != codes.NotFound {
		t.Fatalf("%s: expected NotFound, got %v", name, err)
	}
	// The caller still gets the real status message.
	if !strings.Contains(status.Convert(err).Message(), "a@example.com") {
		t.Fatalf("%s: caller error lost its message: %v", name, err)
	}

	serverSC := <-peer.stub.seen
	if propagated := serverSC.TraceID() == parent.SpanContext().TraceID(); propagated != tracingEnabled {
		t.Fatalf("%s: trace propagated to server = %v, want %v", name, propagated, tracingEnabled)
	}

	spans := clientSpans(peer.rec)
	if !tracingEnabled {
		if len(spans) != 0 {
			t.Fatalf("%s: tracing disabled but got %d client spans", name, len(spans))
		}
		return
	}
	if len(spans) != 1 {
		t.Fatalf("%s: expected 1 client span, got %d", name, len(spans))
	}
	if spans[0].Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Errorf("%s: client span parent = %s, want caller span", name, spans[0].Parent().SpanID())
	}
	if desc := spans[0].Status().Description; strings.Contains(desc, "example.com") {
		t.Errorf("%s: span status description leaks the status message: %q", name, desc)
	}
}

// TestModule_Tracing checks, per named client, that with tracing enabled the
// client creates a span (status message scrubbed) and propagates the trace to
// the peer, and that with tracing disabled neither happens.
func TestModule_Tracing(t *testing.T) {
	peer := startTracedPeer(t)

	for _, tc := range []struct {
		name    string
		enabled bool
	}{{"enabled", true}, {"disabled", false}} {
		t.Run(tc.name, func(t *testing.T) {
			clients := initClients(t, peer.addr, tc.enabled)
			for _, name := range clients.Names() {
				checkTracedCall(t, peer, clients, name, tc.enabled)
			}
		})
	}
}
