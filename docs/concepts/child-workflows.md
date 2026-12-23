# Child workflows

## What it is

A **child workflow** is a workflow that a parent workflow starts and waits for. Use one when a piece of work is big enough to have its own steps, its own ID, and its own journal. For example, a "webhook" that a "batch" starts for each item.

The parent gets the child's result, or its error. The child is a normal run with its own row in the database.

## How to use it

Start the child and wait for its result:

```go
import (
    sutra "github.com/debrajrout/sutra/sdk"
    "github.com/debrajrout/sutra/sdk/api"
)

func ParentWorkflow(ctx sutra.Context, in ParentIn) (string, error) {
    opts := sutra.ChildOptions{
        ID:                "receipt-" + in.OrderID, // the child's own workflow ID
        ParentClosePolicy: api.ParentCloseRequestCancel,
    }
    out, err := sutra.ExecuteChildWorkflow[string](ctx, opts, "SendReceipt", in.Receipt).Get(ctx)
    if err != nil {
        return "", err
    }
    return "child said: " + out, nil
}
```

`ChildOptions` fields:

| Field | Meaning | Default |
|---|---|---|
| `ID` | The child's workflow ID. Required. | none |
| `Queue` | The queue that runs the child | The parent's queue |
| `ParentClosePolicy` | What happens to the child when the parent closes first (see below) | `TERMINATE` |
| `Tags` | Search tags for the child (see [Tags, search and state](tags-search-state.md)) | none |

### Parent-close policies

When the parent closes before the child does, the policy decides what happens:

| Policy | What the child gets | Use it for |
|---|---|---|
| `TERMINATE` (default) | Terminated at once. Status `TERMINATED`. | Work that must not outlive its parent |
| `REQUEST_CANCEL` | A cancel request. The child can clean up and close as `CANCELED`. | Work that should stop cleanly |
| `ABANDON` | Nothing. The child keeps running. | Work that should outlive its parent |

Use the constants from `sdk/api`: `api.ParentCloseTerminate`, `api.ParentCloseRequestCancel`, `api.ParentCloseAbandon`. You can also pass the plain strings `"TERMINATE"`, `"REQUEST_CANCEL"` or `"ABANDON"`.

### If the parent is canceled

If the parent's context is canceled while it waits, the child is asked to cancel. `Get` returns `ErrCanceled`. Use `sutra.IsCanceled(err)` to check.

### Getting the child's error

If the child fails, `Get` returns an error with the child's own error type. So you can check it with `errors.As` on `*sutra.Error`.

## On failure

| What happens | Result |
|---|---|
| The child's ID is already running | The step fails at once with type `ChildAlreadyStarted`. It is not retried. |
| The child returns an error | The parent's `Get` returns that error (same type). |
| The parent closes first (`TERMINATE`) | The child is terminated. Its status is `TERMINATED`. |
| The parent closes first (`REQUEST_CANCEL`) | The child gets a cancel request. |
| The parent closes first (`ABANDON`) | The child keeps running on its own. |
| A worker crashes while the child runs | Nothing is lost. The child has its own journal and its own tasks. |

The parent and child change state in the same transaction when the parent closes. So a child is never left half-linked.

## Limits

- Only **open** runs block a duplicate child ID. Once the old child has closed, the ID can be used again.
- The child's ID must be unique among open runs. Use a name that includes the parent's ID or a unique key.
- `ExecuteChildWorkflow` does not start a new child if the parent is already canceled. It returns `ErrCanceled`.
- Keep the child's input and output small. They are stored as JSON. Large data goes in GCS (see [Payloads and GCS](payloads-and-gcs.md)).
- **Timeouts.** Set `ExecutionTimeout` (the child's whole workflow, across continue-as-new) and `RunTimeout` (one run) in `ChildOptions`. If the child passes one, it closes as `TIMED_OUT`, and the parent's child step fails. See [Timeouts and deadlines](timeouts-and-deadlines.md).

## See also

- [Cancel, terminate and continue-as-new](cancel-terminate-continue-as-new.md)
- [Select and cancel scopes](select-and-cancel.md)
- [Workflows and the step journal](workflows-and-journal.md)
