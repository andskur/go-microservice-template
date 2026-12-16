// Package tracing implements the optional OpenTelemetry tracing module.
//
// Init installs a global TracerProvider (OTLP exporter, ParentBased
// TraceIDRatio sampler) and the W3C TraceContext + Baggage propagator, so
// instrumentation elsewhere (otelhttp, otelgrpc, NATS headers, ...) only has
// to use the otel globals. When the module is not registered the globals stay
// no-op and instrumentation costs next to nothing.
package tracing

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"

	"microservice-template/config"
	"microservice-template/pkg/logger"
)

// Supported OTLP protocols.
const (
	ProtocolGRPC = "grpc"
	ProtocolHTTP = "http"
)

// Log field names added to entries that carry a span context.
const (
	FieldTraceID = "trace_id"
	FieldSpanID  = "span_id"
)

// maxShutdown bounds the final span flush in Stop.
const maxShutdown = 5 * time.Second

var registerLogFields sync.Once

// Module implements module.Module for OpenTelemetry tracing.
type Module struct {
	config   *config.TracingConfig
	provider *sdktrace.TracerProvider
	// exporter overrides the OTLP exporter (tests).
	exporter sdktrace.SpanExporter
	service  string
	version  string
	env      string
}

// NewModule creates the tracing module. service, version and env become
// resource attributes (service.name, service.version, deployment.environment.name).
func NewModule(cfg *config.TracingConfig, service, version, env string) *Module {
	return &Module{config: cfg, service: service, version: version, env: env}
}

// Name returns the module name.
func (m *Module) Name() string {
	return "tracing"
}

// Init validates config, builds the exporter and installs the global
// TracerProvider and propagator. It is idempotent.
func (m *Module) Init(ctx context.Context) error {
	if m.provider != nil {
		return nil
	}
	if err := validate(m.config); err != nil {
		return err
	}

	exporter := m.exporter
	if exporter == nil {
		var err error
		if exporter, err = newExporter(ctx, m.config); err != nil {
			return fmt.Errorf("create otlp exporter: %w", err)
		}
	}

	res, err := resource.New(ctx,
		resource.WithFromEnv(), // OTEL_RESOURCE_ATTRIBUTES / OTEL_SERVICE_NAME
		resource.WithTelemetrySDK(),
		resource.WithSchemaURL(semconv.SchemaURL),
		resource.WithAttributes(
			semconv.ServiceName(m.service),
			semconv.ServiceVersion(m.version),
			semconv.DeploymentEnvironmentNameKey.String(m.env),
		),
	)
	if err != nil {
		return fmt.Errorf("build tracing resource: %w", err)
	}

	m.provider = sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(m.config.SampleRatio))),
	)

	otel.SetTracerProvider(m.provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Log().Warnf("opentelemetry: %v", err)
	}))
	registerLogFields.Do(func() { logger.RegisterContextExtractor(LogFields) })

	logger.Log().Infof("tracing module initialized (protocol: %s, endpoint: %s, sample_ratio: %v)",
		m.config.Protocol, m.config.Endpoint, m.config.SampleRatio)
	return nil
}

// Start is a no-op; spans are exported in the background by the batcher.
func (m *Module) Start(_ context.Context) error {
	return nil
}

// Stop flushes pending spans and shuts the provider down within ctx's deadline.
// It is idempotent.
func (m *Module) Stop(ctx context.Context) error {
	if m.provider == nil {
		return nil
	}
	logger.Log().Info("stopping tracing module")

	// Bound the flush so an unreachable collector cannot stall shutdown.
	ctx, cancel := context.WithTimeout(ctx, maxShutdown)
	defer cancel()

	provider := m.provider
	m.provider = nil
	if err := provider.Shutdown(ctx); err != nil {
		return fmt.Errorf("shutdown tracer provider: %w", err)
	}
	return nil
}

// HealthCheck always succeeds: a missing collector must not mark the service unhealthy.
func (m *Module) HealthCheck(_ context.Context) error {
	return nil
}

// LogFields returns trace_id/span_id for a context carrying a valid span.
func LogFields(ctx context.Context) logrus.Fields {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return nil
	}
	return logrus.Fields{
		FieldTraceID: sc.TraceID().String(),
		FieldSpanID:  sc.SpanID().String(),
	}
}

func validate(cfg *config.TracingConfig) error {
	if cfg == nil {
		return fmt.Errorf("tracing config is required")
	}
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return fmt.Errorf("tracing.endpoint is required")
	}
	if cfg.SampleRatio < 0 || cfg.SampleRatio > 1 {
		return fmt.Errorf("tracing.sample_ratio must be between 0 and 1, got %v", cfg.SampleRatio)
	}
	switch strings.ToLower(cfg.Protocol) {
	case ProtocolGRPC, ProtocolHTTP:
		return nil
	default:
		return fmt.Errorf("tracing.protocol must be %q or %q, got %q", ProtocolGRPC, ProtocolHTTP, cfg.Protocol)
	}
}

// newExporter creates an OTLP exporter. Neither transport connects eagerly,
// so an unavailable collector does not block startup.
func newExporter(ctx context.Context, cfg *config.TracingConfig) (sdktrace.SpanExporter, error) {
	if strings.ToLower(cfg.Protocol) == ProtocolHTTP {
		opts := []otlptracehttp.Option{otlptracehttp.WithEndpoint(cfg.Endpoint)}
		if cfg.Insecure {
			opts = append(opts, otlptracehttp.WithInsecure())
		}
		return otlptracehttp.New(ctx, opts...)
	}

	opts := []otlptracegrpc.Option{otlptracegrpc.WithEndpoint(cfg.Endpoint)}
	if cfg.Insecure {
		opts = append(opts, otlptracegrpc.WithInsecure())
	}
	return otlptracegrpc.New(ctx, opts...)
}
