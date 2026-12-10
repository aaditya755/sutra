// Package tracing is Sutra's OpenTelemetry tracing (docs/concepts/tracing.md).
//
// It is off by default (SUTRA_TRACING=off): no exporter is created and the global
// tracer provider stays the OpenTelemetry no-op one, so a span costs a few
// nanoseconds and nothing leaves the process. With SUTRA_TRACING=on, spans go to an
// OTLP/HTTP collector configured by the standard OTEL_ environment variables
// (OTEL_EXPORTER_OTLP_ENDPOINT, OTEL_EXPORTER_OTLP_TRACES_ENDPOINT, OTEL_EXPORTER_OTLP_HEADERS,
// OTEL_SERVICE_NAME, OTEL_TRACES_SAMPLER, OTEL_TRACES_SAMPLER_ARG, ...).
//
// Trace context travels as W3C traceparent: in HTTP headers (client → server,
// worker → server) and in the database (runs.trace_ctx, steps.trace_ctx), so a
// worker's workflow-task and activity spans join the trace that started the run.
package tracing

import (
	"context"
	"log/slog"
	"sync/atomic"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/debrajrout/sutra/internal/metrics"
)

// Name is the instrumentation scope of the server's spans.
const Name = "github.com/debrajrout/sutra/server"

// on is set by Setup; while false the HTTP layer skips spans entirely (no context
// copy, no header parse), so tracing off costs one boolean check per request.
var on atomic.Bool

// Enabled reports whether Setup turned tracing on.
func Enabled() bool { return on.Load() }

// Tracer returns the server tracer (a no-op tracer while tracing is off).
func Tracer() trace.Tracer { return otel.Tracer(Name) }

// Setup turns tracing on: an OTLP/HTTP exporter from the OTEL_ environment variables,
// a batching tracer provider and the W3C trace-context propagator. It returns a
// function that flushes and stops the exporter (call it at shutdown).
func Setup(ctx context.Context, version string, log *slog.Logger) (func(context.Context) error, error) {
	exp, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(
		semconv.ServiceName("sutra"), semconv.ServiceVersion(version)))
	if err != nil {
		res = resource.Default()
	}
	// resource.Default() reads OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES; those win.
	if env, err := resource.New(ctx, resource.WithFromEnv()); err == nil {
		if merged, err := resource.Merge(res, env); err == nil {
			res = merged
		}
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(&countingExporter{SpanExporter: exp}), sdktrace.WithResource(res))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		metrics.TracingExportErrors.Inc()
		log.Warn("tracing error", "error", err)
	}))
	metrics.TracingEnabled.Set(1)
	on.Store(true)
	log.Info("tracing on: spans go to the OTLP collector set by OTEL_EXPORTER_OTLP_* settings")
	return tp.Shutdown, nil
}

// countingExporter counts exported spans and failed exports for the metrics.
type countingExporter struct{ sdktrace.SpanExporter }

func (c *countingExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	err := c.SpanExporter.ExportSpans(ctx, spans)
	if err != nil {
		// The error itself reaches the error handler (one count there).
		metrics.TracingSpansDropped.Add(float64(len(spans)))
		return err
	}
	metrics.TracingSpansExported.Add(float64(len(spans)))
	return nil
}

var w3c = propagation.TraceContext{}

// TraceParent returns the W3C traceparent of the span in ctx, or "" when there is
// none (tracing off, or an unsampled request with no parent).
func TraceParent(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	c := propagation.MapCarrier{}
	w3c.Inject(ctx, c)
	return c["traceparent"]
}

// ContextWithParent returns ctx carrying the remote span context of a stored
// traceparent ("" = ctx unchanged).
func ContextWithParent(ctx context.Context, traceparent string) context.Context {
	if traceparent == "" {
		return ctx
	}
	return w3c.Extract(ctx, propagation.MapCarrier{"traceparent": traceparent})
}

// SetError marks a span as failed.
func SetError(span trace.Span, err error) {
	if err != nil && span.IsRecording() {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
}

// Attr is a short alias used by callers.
func Attr(k, v string) attribute.KeyValue { return attribute.String(k, v) }
