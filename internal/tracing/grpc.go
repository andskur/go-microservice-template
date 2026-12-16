package tracing

import (
	"context"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc/filters"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
)

// GRPCServerHandler returns the otelgrpc server stats handler (server spans,
// trace context extraction; health checks not traced) with status messages
// scrubbed from span status descriptions.
func GRPCServerHandler() stats.Handler {
	return ScrubStatusMessages(otelgrpc.NewServerHandler(
		otelgrpc.WithFilter(filters.Not(filters.HealthCheck())),
	))
}

// GRPCClientHandler returns the otelgrpc client stats handler (client spans,
// trace context injection) with status messages scrubbed from span status
// descriptions.
func GRPCClientHandler() stats.Handler {
	return ScrubStatusMessages(otelgrpc.NewClientHandler())
}

// ScrubStatusMessages wraps h so that, when an RPC ends with an error, h only
// sees a status carrying the code (message = code name). otelgrpc copies the
// status message into the span status description, and handlers may put user
// input in it; spans must carry codes and ids only. The RPC's real error, as
// returned to the caller, is not changed.
func ScrubStatusMessages(h stats.Handler) stats.Handler {
	return scrubStatusHandler{Handler: h}
}

type scrubStatusHandler struct {
	stats.Handler
}

// HandleRPC implements stats.Handler.
func (h scrubStatusHandler) HandleRPC(ctx context.Context, rs stats.RPCStats) {
	if end, ok := rs.(*stats.End); ok && end.Error != nil {
		scrubbed := *end
		code := status.Code(end.Error)
		scrubbed.Error = status.Error(code, code.String())
		rs = &scrubbed
	}
	h.Handler.HandleRPC(ctx, rs)
}
