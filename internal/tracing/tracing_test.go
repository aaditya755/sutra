package tracing

import (
	"context"
	"errors"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// A caller's "sampled" flag must not force the server to record: with ratio 0 a
// remote sampled parent is dropped; with ratio 1 a remote unsampled parent is kept.
func TestSamplerIgnoresRemoteSampledFlag(t *testing.T) {
	tid, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	for _, c := range []struct {
		ratio   float64
		flags   trace.TraceFlags
		sampled bool
	}{{0, trace.FlagsSampled, false}, {1, 0, true}} {
		rec := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(Sampler(c.ratio)), sdktrace.WithSpanProcessor(rec))
		parent := trace.ContextWithRemoteSpanContext(context.Background(),
			trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: c.flags, Remote: true}))
		_, span := tp.Tracer("t").Start(parent, "x")
		if span.SpanContext().IsSampled() != c.sampled {
			t.Fatalf("ratio %v, remote flags %v: sampled=%v", c.ratio, c.flags, span.SpanContext().IsSampled())
		}
		span.End()
	}
}

func TestSetErrorTruncates(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	_, span := tp.Tracer("t").Start(context.Background(), "x")
	SetError(span, errors.New(strings.Repeat("stack ", 1000)))
	span.End()
	s := rec.Ended()[0]
	if len(s.Status().Description) > 260 {
		t.Fatalf("status %d bytes", len(s.Status().Description))
	}
}
