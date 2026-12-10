package nats

import (
	"context"

	natsgo "github.com/nats-io/nats.go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// tracerName is the instrumentation scope for spans started by this package.
const tracerName = "microservice-template/internal/nats"

// headerCarrier adapts NATS message headers to an OpenTelemetry TextMapCarrier.
type headerCarrier natsgo.Header

var _ propagation.TextMapCarrier = headerCarrier{}

// Get returns the first value for key.
func (c headerCarrier) Get(key string) string {
	return natsgo.Header(c).Get(key)
}

// Set replaces the values for key.
func (c headerCarrier) Set(key, value string) {
	natsgo.Header(c).Set(key, value)
}

// Keys lists all header keys.
func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

// injectTrace writes the trace context of ctx into the message headers using
// the global propagator (a no-op unless one is installed, e.g. by an OTel module).
func injectTrace(ctx context.Context, msg *natsgo.Msg) {
	if msg.Header == nil {
		msg.Header = natsgo.Header{}
	}
	otel.GetTextMapPropagator().Inject(ctx, headerCarrier(msg.Header))
}

// startConsumerSpan extracts the trace context from message headers and starts a consumer span.
func startConsumerSpan(ctx context.Context, subject, durable string, header natsgo.Header) (context.Context, trace.Span) {
	if header != nil {
		ctx = otel.GetTextMapPropagator().Extract(ctx, headerCarrier(header))
	}
	return otel.Tracer(tracerName).Start(ctx, "process "+subject,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "nats"),
			attribute.String("messaging.destination.name", subject),
			attribute.String("messaging.consumer.group.name", durable),
		),
	)
}

// startProducerSpan starts a producer span for a publish.
func startProducerSpan(ctx context.Context, subject string) (context.Context, trace.Span) {
	return otel.Tracer(tracerName).Start(ctx, "send "+subject,
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			attribute.String("messaging.system", "nats"),
			attribute.String("messaging.destination.name", subject),
		),
	)
}
