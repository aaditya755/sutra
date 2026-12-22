# Go worker on the orders queue

Save as main.go in a project using github.com/debrajrout/sutra/sdk. Set SUTRA_URL and SUTRA_API_KEY for a worker in the default namespace. This example performs no external writes.

```go
package main

import (
    "context"
    "log"
    "os"
    "os/signal"
    "time"

    sutra "github.com/debrajrout/sutra/sdk"
)

func OrderWorkflow(ctx sutra.Context, id string) (string, error) {
    opts := sutra.ActivityOptions{
        StartToClose: 10 * time.Second,
        RetryPolicy: &sutra.RetryPolicy{InitialInterval: time.Second, MaxAttempts: 3},
    }
    return sutra.ExecuteActivity[string](ctx, "Receipt", id, opts).Get(ctx)
}

func receipt(_ context.Context, id string) (string, error) {
    return "receipt-" + id, nil
}

func main() {
    c, err := sutra.NewClient(sutra.ClientOptions{
        URL: os.Getenv("SUTRA_URL"), APIKey: os.Getenv("SUTRA_API_KEY"),
    })
    if err != nil { log.Fatal(err) }
    w := sutra.NewWorker(c, "orders", sutra.WorkerOptions{})
    sutra.RegisterWorkflow(w, "OrderWorkflow", OrderWorkflow)
    sutra.RegisterActivity(w, "Receipt", receipt)
    ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
    defer stop()
    w.Start()
    defer w.Stop()
    <-ctx.Done()
}
```

In a separate API process with its own client key, use this call with a standard context and a Sutra client. The worker expects a string input. Use a dedicated queue if the demo worker is also running.

```go
run, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: "order-42", Queue: "orders"}, "OrderWorkflow", "42")
```
