# 0010: OpenTelemetry tracing, off by default

**Status:** accepted · 2026-12-10

## Context

Operators need to follow one workflow across the client, the Sutra server, and the worker. Without tracing, each service's logs have to be joined by hand. Tracing also costs some work, and a trace backend can be down or slow.

## Decision

- Use the OpenTelemetry standard, sending spans over OTLP/HTTP.
- The server has `SUTRA_TRACING=off` by default. When it is on, the standard `OTEL_*` settings are used.
- The SDK uses only the OpenTelemetry API. The application installs its own `TracerProvider`. With none installed, the SDK does no tracing work.
- The server saves the trace context on the run and on each step (`runs.trace_ctx`, `steps.trace_ctx`), so the worker's spans join the same trace.
- Tracing failures never change a workflow. Spans that cannot be sent are dropped and counted (`sutra_tracing_spans_dropped_total`).

## Alternatives rejected

- **On by default.** Every deployment would pay the export cost and depend on a collector. A collector outage would then show up as noise in every environment.
- **A vendor SDK.** It would tie the server and the apps to one vendor's API. OpenTelemetry lets each team pick the backend. Locally, the compose file uses Jaeger.

## Why

- With tracing off, the HTTP layer does one boolean check per request.
- With no provider installed, a benchmark measured about 100 ns and 3 allocations per span.
- Turning it on is one setting, and it can be turned off again the same way.

## See also

- [Tracing](../concepts/tracing.md)
- [Settings](../reference/settings.md#scale-and-observability-settings)
- [Decision 0009: sticky workers](0009-sticky-workers.md)
