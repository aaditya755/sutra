# Sutra Go SDK

Write durable workflows in Go. Sutra is a self-hosted workflow engine that saves each step in PostgreSQL, so workflows resume after crashes and deploys.

**[Build a Go service with Sutra](../docs/guides/service-integration.md)** · [Feature guide](../docs/guides/service-integration.md#feature-guide) · [Runnable API and worker](../examples/orders/) · [API reference](https://pkg.go.dev/github.com/debrajrout/sutra/sdk)

Go 1.26. Import `github.com/debrajrout/sutra/sdk`. Use the matching beta.3 server and SDK.

```sh
go get github.com/debrajrout/sutra/sdk@v0.1.0-beta.5
```

The [complete runnable order](../examples/hello/main.go) uses the root module's local replacement. Start the [quickstart](../README.md), then run `go run ./examples/hello`. For another endpoint set both SUTRA_URL and SUTRA_API_KEY. Give application workers scoped credentials. Keep workers alive to serve new requests.

## Change a live workflow

Replay re-executes workflow code against recorded steps. Deterministic code must produce compatible commands in order. Use SDK time and signals, sort map keys and put I/O, random values and wall-clock reads in activities. A matching journal cannot prove identical business logic. Detected incompatible commands or unsupported versions can block a run.

Before inserting a step, guard it with `if sutra.GetVersion(ctx, "fraud-v1", sutra.DefaultVersion, 1) == 1 { /* new activity */ }`. Keep the previous branch and compatible JSON decoders until old runs and replay fixtures age out. Keep registered names stable. Use [NewReplayer with exported histories](../docs/guides/replay-testing.md) in CI. Treat histories as sensitive.

An expired lease permits reassignment. A late result cannot commit using an obsolete token. An activity can still execute twice if its effect succeeds before a crash. Use a stable operation ID at the external system. Retry starts with the same request ID.

[Sticky execution](../docs/concepts/sticky-workers.md) is off by default. Enable SUTRA_STICKY=on and set WorkerOptions.StickyCacheSize above zero. The worker holds paused workflows and buffered values in memory. Eviction or worker loss costs a replay and may delay routing. Size for retained data as well as entry count.
