package sutra

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// Tracing (docs/concepts/tracing.md). The SDK uses the OpenTelemetry API only: spans
// go to whatever TracerProvider the application installed with
// otel.SetTracerProvider. With none installed (the default) every span is a no-op and
// costs a few nanoseconds; nothing is sent anywhere.
//
// Trace context travels as W3C traceparent on every request to the server, and comes
// back on workflow and activity tasks (the run's and the step's trace context), so a
// trace goes client → server → workflow task → activity across processes.

const tracerName = "github.com/debrajrout/sutra/sdk"

func tracer() trace.Tracer { return otel.Tracer(tracerName) }

var w3c = propagation.TraceContext{}

// injectTrace adds the traceparent of the span in ctx (if any) to a request.
func injectTrace(ctx context.Context, h http.Header) {
	if trace.SpanContextFromContext(ctx).IsValid() {
		w3c.Inject(ctx, propagation.HeaderCarrier(h))
	}
}

// withTraceParent returns ctx with the remote parent of a task's trace context.
func withTraceParent(ctx context.Context, traceparent string) context.Context {
	if traceparent == "" {
		return ctx
	}
	return w3c.Extract(ctx, propagation.MapCarrier{"traceparent": traceparent})
}
