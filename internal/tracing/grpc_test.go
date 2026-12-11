package tracing

import (
	"context"
	"net"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	proto "microservice-template/api/proto/userservice"
)

const leakyMessage = "user a@example.com born 1990-01-02"

// leakyUserService returns errors whose messages carry user data.
type leakyUserService struct {
	proto.UnimplementedUserServiceServer
	code codes.Code
}

func (s *leakyUserService) GetUserByEmail(context.Context, *proto.EmailRequest) (*proto.User, error) {
	return nil, status.Error(s.code, leakyMessage)
}

func TestGRPCHandlers_ScrubStatusMessages(t *testing.T) {
	// Internal is recorded as a span error on both sides; NotFound and
	// InvalidArgument on the client side.
	for _, code := range []codes.Code{codes.Internal, codes.NotFound, codes.InvalidArgument} {
		t.Run(code.String(), func(t *testing.T) {
			restoreGlobals(t)
			rec := tracetest.NewSpanRecorder()
			otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))

			lis := bufconn.Listen(1 << 20)
			srv := grpc.NewServer(grpc.StatsHandler(GRPCServerHandler()))
			proto.RegisterUserServiceServer(srv, &leakyUserService{code: code})
			go func() { _ = srv.Serve(lis) }()
			t.Cleanup(srv.Stop)

			conn, err := grpc.NewClient("passthrough:///bufnet",
				grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
					return lis.DialContext(ctx)
				}),
				grpc.WithTransportCredentials(insecure.NewCredentials()),
				grpc.WithStatsHandler(GRPCClientHandler()),
			)
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			t.Cleanup(func() { _ = conn.Close() })

			_, err = proto.NewUserServiceClient(conn).GetUserByEmail(context.Background(), &proto.EmailRequest{})
			// The caller still gets the real status.
			if st := status.Convert(err); st.Code() != code || st.Message() != leakyMessage {
				t.Fatalf("caller error = %v, want code %v with the original message", err, code)
			}

			srv.Stop() // ensure the server span has ended
			spans := rec.Ended()
			if len(spans) != 2 {
				t.Fatalf("expected client and server spans, got %d", len(spans))
			}
			assertNoMessageInSpans(t, spans)
		})
	}
}

// assertNoMessageInSpans fails when the leaky status message shows up in a
// span's status description, attributes or events.
func assertNoMessageInSpans(t *testing.T, spans []sdktrace.ReadOnlySpan) {
	t.Helper()
	leaks := func(v string) bool { return strings.Contains(v, "example.com") || strings.Contains(v, "1990") }
	for _, s := range spans {
		if leaks(s.Status().Description) {
			t.Errorf("%v span status description leaks the message: %q", s.SpanKind(), s.Status().Description)
		}
		attrs := s.Attributes()
		for _, ev := range s.Events() {
			attrs = append(attrs, ev.Attributes...)
		}
		for _, kv := range attrs {
			if leaks(kv.Value.String()) {
				t.Errorf("%v span attribute %s leaks the message", s.SpanKind(), kv.Key)
			}
		}
	}
}

// TestScrubStatusMessages_PassesThrough checks non-error stats are forwarded unchanged.
func TestScrubStatusMessages_PassesThrough(t *testing.T) {
	var got []interface{}
	h := ScrubStatusMessages(recordingHandler{got: &got})

	begin := &stats.Begin{}
	ok := &stats.End{}
	failed := &stats.End{Error: status.Error(codes.Internal, leakyMessage)}
	h.HandleRPC(context.Background(), begin)
	h.HandleRPC(context.Background(), ok)
	h.HandleRPC(context.Background(), failed)

	if got[0] != begin || got[1] != ok {
		t.Fatalf("non-error stats must be forwarded as-is")
	}
	scrubbed, isEnd := got[2].(*stats.End)
	if !isEnd || status.Convert(scrubbed.Error).Message() != codes.Internal.String() ||
		status.Code(scrubbed.Error) != codes.Internal {
		t.Fatalf("expected code-only status, got %v", got[2])
	}
	if status.Convert(failed.Error).Message() != leakyMessage {
		t.Fatalf("the original stats must not be modified")
	}
}

type recordingHandler struct {
	got *[]interface{}
}

func (recordingHandler) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context { return ctx }
func (r recordingHandler) HandleRPC(_ context.Context, rs stats.RPCStats) {
	*r.got = append(*r.got, rs)
}
func (recordingHandler) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context {
	return ctx
}
func (recordingHandler) HandleConn(context.Context, stats.ConnStats) {}
