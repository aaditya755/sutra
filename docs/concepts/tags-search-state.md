# Tags, search and live state

## What it is

- **Tags** are small labels on a run, such as `customer=acme` or `stage=payment`. You can search runs by their tags.
- **State** is one small value the workflow publishes about itself, such as `{"progress": 42}`. Anyone can read it. It works even when no worker is running.

Use tags to find runs. Use state to see what a run is doing now.

## How to use it

### Tags at start

```go
run, err := c.StartWorkflow(ctx, sutra.StartOptions{
    ID:    "order-42",
    Queue: "orders",
    Tags:  map[string]any{"customer": "acme", "stage": "new"},
}, "OrderWorkflow", order)
```

### Tags from the workflow

```go
func TagsWF(ctx sutra.Context, in map[string]string) (string, error) {
    tags := map[string]any{}
    for k, v := range in {
        tags[k] = v
    }
    sutra.SetTags(ctx, tags)

    sutra.GetSignalChannel(ctx, "done").Receive(ctx, nil)
    sutra.SetTags(ctx, map[string]any{"stage": "finished"})
    return "ok", nil
}
```

`SetTags` adds keys or changes them. Keys you do not pass are kept.

### Search

```go
runs, err := c.ListWorkflows(ctx, sutra.ListOptions{
    Status: "RUNNING",
    Tags:   map[string]string{"customer": "acme", "stage": "finished"},
    Limit:  50,
})
```

This returns runs whose tags match **all** the values you give. The list is newest first. Each run includes its `tags`, but not its `input`.

Over HTTP, the same search is `GET /api/v1/namespaces/{ns}/workflows?tag.customer=acme&tag.stage=finished`.

### State

Inside the workflow, publish a value:

```go
sutra.SetState(ctx, map[string]int{"progress": 42})
```

Outside, read it with `Describe`:

```go
run, err := c.Describe(ctx, "order-42", "")
// run.State holds the last value that SetState saved
```

The last value wins. Keep it small: a status and a count, not the whole data set.

## On failure

| What happens | Result |
|---|---|
| Worker crashes before a task is saved | Tags and state from that task are not saved. The next task sets them again. |
| Run finishes | Tags and state stay on the closed run. You can still search for them. |
| A tag value is not a plain string when you search | Search compares text. Store the values you will search for as strings. |
| `SetState` is called with a value that cannot become JSON | The workflow code panics (a `Panic` task error). |

## Limits

- Tags are for search, not for storing data. Keep them few and short.
- Search matches exact values only. There is no "starts with" or range search.
- A replacement worker reads the last committed tags and state. Replaying a previous task does not republish its progress. For example, renaming a label in a new build leaves a waiting order unchanged until a live task updates it.
- State is one value per run, and each new `SetState` replaces the old one.
- `ListWorkflows` returns up to 1000 runs. Use `Limit` to keep it small.
- Tags and state are not signals. Do not wait on them from another service. Use a signal instead.

## See also

- [Child workflows](child-workflows.md): tags on a child
- [Concurrency and queue limits](concurrency-and-queue-limits.md)
- [HTTP API](../reference/http-api.md)
