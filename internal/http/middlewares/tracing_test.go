package middlewares

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

const (
	parentTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	traceparent   = "00-" + parentTraceID + "-00f067aa0ba902b7-01"
	sensitiveURL  = "/api/v1/oracle?birth_date=1990-01-02&birth_place=Utrecht&note=peanuts"
)

func installTracing(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	prevTP, prevProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	})
	return rec
}

func sensitiveRequest() *http.Request {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, sensitiveURL,
		strings.NewReader("body"))
	req.RemoteAddr = "198.51.100.9:54321"
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	req.Header.Set("X-Real-IP", "203.0.113.7")
	req.Header.Set("Forwarded", "for=203.0.113.7")
	req.Header.Set("User-Agent", "secret-agent/1.0")
	req.Header.Set("traceparent", traceparent)
	req.Header.Set("baggage", "user=u-1")
	return req
}

// seenRequest records what the next handler received.
type seenRequest struct {
	query, xff, userAgent, remoteAddr, body, baggage string
	spanID                                           trace.SpanID
}

func captureNext(seen *seenRequest) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*seen = seenRequest{
			query:      r.URL.RawQuery,
			xff:        r.Header.Get("X-Forwarded-For"),
			userAgent:  r.UserAgent(),
			remoteAddr: r.RemoteAddr,
			body:       string(b),
			spanID:     trace.SpanContextFromContext(r.Context()).SpanID(),
			baggage:    baggage.FromContext(r.Context()).Member("user").Value(),
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func TestTracing_DoesNotRecordPersonalData(t *testing.T) {
	rec := installTracing(t)
	var seen seenRequest
	Tracing(TracingOptions{})(captureNext(&seen)).ServeHTTP(httptest.NewRecorder(), sensitiveRequest())

	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	span := spans[0]
	forbidden := map[attribute.Key]bool{
		"url.query": true, "client.address": true, "user_agent.original": true,
		"network.peer.address": true, "network.peer.port": true, "url.full": true,
	}
	for _, kv := range span.Attributes() {
		if forbidden[kv.Key] {
			t.Errorf("span must not record %s (= %q)", kv.Key, kv.Value.String())
		}
		v := kv.Value.String()
		for _, leak := range []string{"1990", "Utrecht", "peanuts", "203.0.113.7", "198.51.100.9", "secret-agent"} {
			if strings.Contains(v, leak) {
				t.Errorf("attribute %s leaks %q: %q", kv.Key, leak, v)
			}
		}
	}

	// The handler still sees the original request, inside the span.
	if seen.query != "birth_date=1990-01-02&birth_place=Utrecht&note=peanuts" {
		t.Errorf("handler query = %q", seen.query)
	}
	if seen.xff != "203.0.113.7" || seen.userAgent != "secret-agent/1.0" || seen.remoteAddr != "198.51.100.9:54321" {
		t.Errorf("handler lost request data: %+v", seen)
	}
	if seen.body != "body" {
		t.Errorf("handler body = %q", seen.body)
	}
	if seen.spanID != span.SpanContext().SpanID() {
		t.Errorf("handler context does not carry the server span")
	}
	// Not public: the incoming trace context is the parent, baggage is kept.
	if span.Parent().TraceID().String() != parentTraceID {
		t.Errorf("parent trace id = %s, want %s", span.Parent().TraceID(), parentTraceID)
	}
	if seen.baggage != "u-1" {
		t.Errorf("baggage = %q, want propagated", seen.baggage)
	}
}

func TestTracing_PublicEndpoint(t *testing.T) {
	rec := installTracing(t)
	var seen seenRequest
	Tracing(TracingOptions{PublicEndpoint: true})(captureNext(&seen)).
		ServeHTTP(httptest.NewRecorder(), sensitiveRequest())

	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	span := spans[0]
	if span.Parent().IsValid() {
		t.Errorf("public endpoint must start a new root span, parent = %v", span.Parent())
	}
	if span.SpanContext().TraceID().String() == parentTraceID {
		t.Errorf("public endpoint must not continue the incoming trace")
	}
	links := span.Links()
	if len(links) != 1 || links[0].SpanContext.TraceID().String() != parentTraceID {
		t.Errorf("expected the remote parent as a link, got %v", links)
	}
	if seen.baggage != "" {
		t.Errorf("public endpoint must drop incoming baggage, got %q", seen.baggage)
	}
}

func TestTracing_ExcludedPathNotTraced(t *testing.T) {
	rec := installTracing(t)
	var seen seenRequest
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/health?x=1", nil)
	Tracing(TracingOptions{ExcludePaths: []string{"/health"}})(captureNext(&seen)).
		ServeHTTP(httptest.NewRecorder(), req)

	if n := len(rec.Ended()); n != 0 {
		t.Fatalf("excluded path created %d span(s)", n)
	}
	if seen.query != "x=1" {
		t.Errorf("handler must get the original request, query = %q", seen.query)
	}
}
