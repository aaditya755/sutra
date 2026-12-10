# Tracing

## What it is

**Tracing** records the path of one workflow across services. Each step of that path is a **span** (a timed piece of work with a start and an end). The spans of one workflow form one **trace**, so you can see the whole path on one timeline. The path goes from your client, to the Sutra server, to your worker.

Tracing is **off by default**. Tracing uses the standard OpenTelemetry format and sends spans over OTLP/HTTP (a standard way to send trace data over HTTP).

## How to use it

**1. Turn it on in the server.** Set `SUTRA_TRACING=on` (default `off`). Then point it at a collector (the service that receives spans), with the standard OpenTelemetry settings:

```bash
SUTRA_TRACING=on
OTEL_EXPORTER_OTLP_ENDPOINT=http://jaeger:4318
OTEL_SERVICE_NAME=sutra
```

The full list is in [Settings](../reference/settings.md#scale-and-observability-settings).

**2. Install a tracer in your app.** The SDK uses only the OpenTelemetry API. Your app must install a `TracerProvider` (the object that makes spans) with `otel.SetTracerProvider`. Without one, the SDK does no tracing work.

**3. Try it locally.** Start Jaeger with the compose profile:

```bash
docker compose -f deploy/compose/docker-compose.yml --profile tracing up -d jaeger
```

- Jaeger UI: http://localhost:16686
- OTLP endpoint from your machine: http://localhost:4318
- OTLP endpoint from inside compose: http://jaeger:4318

What one trace looks like:

1. The client starts a span, `sutra.StartWorkflow <type>`.
2. The server makes a span for each route, named by its route pattern (for example `POST /api/v1/namespaces/{ns}/workflows`). Long polls get no span.
3. The server saves the trace context on the run (`runs.trace_ctx`), in W3C `traceparent` format.
4. The worker starts a span, `sutra.WorkflowTask <type>`. Its parent is the run's trace context, which the server sends with the task.
5. When the worker completes a task, the server saves a span on each new activity step (`steps.trace_ctx`).
6. The worker runs the activity in a span, `sutra.Activity <name>`.

Continue-as-new keeps the same trace context.

Watch these metrics: `sutra_tracing_enabled`, `sutra_tracing_spans_exported_total`, `sutra_tracing_export_errors_total`, and `sutra_tracing_spans_dropped_total`.

## On failure

Tracing never changes how a workflow runs. If the collector is down or slow, spans are **dropped and counted**, and the workflow goes on.

| What happens | Result |
|---|---|
| The collector is down or rejects spans | Export errors are counted in `sutra_tracing_export_errors_total`. Spans that cannot be sent are counted in `sutra_tracing_spans_dropped_total`. |
| Tracing is off | No exporter runs. The HTTP layer does one boolean check per request. |
| The app has no `TracerProvider` | The SDK's span work is small. A benchmark measured about 100 ns and 3 allocations per span. |

## Sampling and what spans contain

- The server keeps a share of traces set by `OTEL_TRACES_SAMPLER_ARG` (0 to 1, default 1), chosen by trace ID. It does **not** follow a caller's "sampled" flag, so a client cannot make the server record every request. Every replica makes the same choice for one trace. In production, set a small share, for example `0.05`.
- Spans carry `sutra.workflow_id`, `sutra.run_id`, `sutra.namespace`, the queue, task number and step number. They do not carry inputs, outputs or signal payloads. If workflow IDs contain private data, keep that in mind when choosing where spans are sent.
- When a task or request fails, the span gets at most 256 bytes of the error text (panic stacks and long workflow errors are cut).

## Limits

- **Off by default.** Each service must be set up to send spans.
- **Sampling** (how many traces are kept) is set with the standard `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG` settings.
- **Long polls get no span**, so they do not fill your trace view.
- **The trace context is stored in the database** (`runs.trace_ctx`, `steps.trace_ctx`). See [Migration 0017 and 0018](../reference/database.md#migration-0017-and-0018-sticky-workers-and-trace-context).
- **One test checks the whole path.** Test TR1 checks that one connected trace covers three services: the e2e client, Sutra, and the worker.

## See also

- [Event history](event-history.md): the step-by-step record of a run
- [Operating Sutra](../guides/operating.md)
- [Decision 0010: OpenTelemetry tracing, off by default](../decisions/0010-opentelemetry-tracing-off-by-default.md)
- [Settings](../reference/settings.md#scale-and-observability-settings)
- [Metrics](../reference/metrics.md)
