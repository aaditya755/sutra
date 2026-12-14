# Replay testing

This guide shows how to catch a bad workflow change **before** it reaches production. The idea: save the histories of real runs, then replay them against your new code in a unit test or in CI. A replay failure can reveal changes that would block a live run.

Background: [Versioning and BLOCKED runs](../concepts/versioning-and-blocked.md) and [Workflows and the step journal](../concepts/workflows-and-journal.md).

## The short version

1. Download real histories with the `sutra-history` command.
2. Keep them in protected storage. Only commit fixtures to `testdata/histories/` after removing secrets and sensitive data and verifying that the fixtures still replay.
3. Write one Go test that replays the folder.
4. Run the test in CI.

## 1. Download histories

`sutra-history` is in the SDK. It needs a key that can read the namespace (a `worker` or `client` key is enough). Set the key in `SUTRA_API_KEY`:

```bash
export SUTRA_API_KEY=...   # never commit this
go run github.com/debrajrout/sutra/sdk/cmd/sutra-history \
    -url https://sutra.internal -ns orders -out testdata/histories \
    -per-type 20 -since 168h
```

Output looks like this (your numbers will differ):

```text
Order                                    20
scanned 240 runs, wrote 20 files, kept 0 existing, into testdata/histories
```

Main flags:

| Flag | Default | Meaning |
|---|---|---|
| `-url` | `$SUTRA_URL` or `http://localhost:7233` | Server URL |
| `-key` | `$SUTRA_API_KEY` | API key |
| `-ns` | `$SUTRA_NAMESPACE` or `default` | Namespace |
| `-out` | `testdata/histories` | Output folder |
| `-per-type` | `20` | Newest runs to keep for each workflow type |
| `-type` | all | Only these workflow types (comma list) |
| `-status` | all | Only these statuses (comma list, for example `COMPLETED,RUNNING`) |
| `-since` | `0` (any age) | Only runs created in this window, for example `168h` |
| `-max-scan` | `10000` | Stop after looking at this many runs |
| `-overwrite` | `false` | Rewrite files that already exist |
| `-workflow` | | Export one workflow ID instead (newest run, or use `-run`) |
| `-run` | | With `-workflow`: one run ID. Works for archived runs too. |
| `-timeout` | `10m` | Give up after this long |

Existing files are kept unless you pass `-overwrite`. So you can re-run the command to add new runs.

To export one run by hand, use `-workflow order-42` (and `-run` for a specific run).

From Go, you can do the same with `client.ExportHistory(ctx, workflowID, runID)`, `sutra.SaveHistory(path, doc)`, or `sutra.DownloadHistories(ctx, client, opts)`.

## 2. Commit the histories

Use `testdata/histories/` for sanitized JSON fixtures. Load sensitive fixtures from protected storage instead. Each one has the run's type, status, input, steps, and signals.

Check first:

- Remove any data you should not keep. Histories contain the payloads (input, results, signal data) of real runs. Do not commit personal data or secrets. If in doubt, export from a development namespace instead.
- Pick runs that show the paths you care about: a retry, a timer, a signal, a child workflow, a run that failed, a run that is still running.

## 3. Write the replay test

Register each workflow with the same name it has in production. Then replay the whole folder:

```go
package orders_test

import (
	"testing"

	sutra "github.com/debrajrout/sutra/sdk"
	"example.com/orders"
)

func TestHistoriesReplay(t *testing.T) {
	r := sutra.NewReplayer()
	sutra.RegisterWorkflow(r, "Order", orders.OrderWorkflow)
	sutra.RegisterWorkflow(r, "Refund", orders.RefundWorkflow)

	if err := r.ReplayHistoryDir("testdata/histories"); err != nil {
		t.Fatal(err)
	}
}
```

The test passes when every history replays. When one does not, the error names the file, the workflow, and the first difference:

```text
replay testdata/histories/Order-42.json (workflow "order-42" run 7f3a..., type Order): step 4: journal has activity "RcAdvance" but code now calls timer "timer"
```

Other calls you may use:

- `r.ReplayHistoryFile(path)` replays one file.
- `r.ReplayHistory(doc)` replays a history you already have in memory.
- `sutra.HistoryFiles(dir)` lists the files in a folder.

For one history, use `errors.As` with `*sutra.ReplayError` to read `Kind` (for example `sutra.ReplayMismatch`, `ReplayExtraStep`, `ReplayMissingStep`, `ReplayOutcome`, `ReplayPanic`, `ReplayUnknownType`, `ReplayBadHistory`) and `Seq` (the step it is about).

A history whose workflow type is not registered fails with `ReplayUnknownType`. Register every type that has a history in the folder.

## 4. Run it in CI

Add a step to your CI pipeline. It runs with the normal Go tests, and needs no server and no database:

```yaml
# GitHub Actions example
- name: Replay workflow histories
  run: go test ./... -run TestHistoriesReplay -count=1
```

Keep the histories in the repository, so every pull request replays them.

When you refresh the histories (step 1 again), review the diff. A new history that fails means the code change needs a fix, or a `GetVersion` guard (see [Versioning](../concepts/versioning-and-blocked.md)).

## Inputs

The replay also checks **inputs**: the data your code passes to each activity and child workflow. It compares them with the input saved in the history. This check is on by default in the replayer.

If an input changed, the error names the step and the field:

```text
step 1: activity "Charge" input differs from history: $.amount: history 100, code 200
```

How the comparison works:

- Inputs are compared as JSON values. These do not count as a change: key order, spaces, HTML escaping (`<` and `<`), and number spelling (`1`, `1.0`, `1e0`).
- Numbers are compared exactly. `0.1` and `0.1000001` are different.
- A step with no saved input is skipped. If a step has a saved input and the new input cannot be encoded as JSON, replay reports `ReplayInputMismatch`.
- Exports include the step inputs (GCS payloads are read in the export). Older files have no inputs. They still replay, and the input check skips those steps.
- To leave the input check out of a download, use `sutra-history -no-inputs`, or `?inputs=false` on the export endpoint.
- To turn the check off in a test, use `sutra.NewReplayerWithOptions(sutra.ReplayerOptions{IgnoreInputs: true})`.
- To compare two saved histories, run `sutra-history -diff A.json B.json`. Add `-ignore-inputs` to skip inputs. It prints the step-by-step differences and exits with `1` when they differ.

Input comparison runs only in offline replay tests.

## What it catches

- A step that was reordered, removed, or renamed. The replay checks the **kind** (activity, timer, signal, child, and so on) and the **name** of each step, in order.
- A new step added in the middle of a path that old runs already took.
- An input that changed, for a step whose history has an input. See [Inputs](#inputs).
- A workflow that now finishes differently from how the run ended (for example, the run completed but the code now fails).
- A workflow type that has no registered code.

## Workflow task boundaries

An offline replay stops at the last workflow task the server saved, even for a running workflow. A live worker reconstructs those past tasks before processing the current one. The SDK remembers the first replay mismatch even if workflow code catches it with recover(). During historical replay, a new step is a mismatch. For example, a newly added local step is rejected before its callback runs.

With migration 0021, the server records which workflow task scheduled each new step. Replay can then catch calls moved between tasks even when their kinds and names still match. The worker also restores the task number and recorded successful attempt for each replayed task. Migration 0022 records the task that issued each workflow cancellation. Replay can detect a missing cancellation when the history contains that record.

Older histories and journals use `scheduled_task=0` or omit the field. Replay still checks their step order, kinds, and names. It skips the task-number match for those steps and uses attempt `1` when the recorded attempt is missing. Older histories without `cancel_task` can miss omitted cancellations. Deploy both migrations and drain old servers, then upgrade all SDK workers before relying on the live checks. Refresh exports to pick up newly recorded data. See [Database](../reference/database.md#replay-boundaries-migration-0021).

## What it does not catch

- **Input changes in steps with no saved input.** Those steps are skipped. Inputs are also not checked if you set `IgnoreInputs`.
- **Changes the history does not record.** Anything in your code that does not make a Sutra call is not checked.
- **Bugs that only show with new data.** A history is one past run. Keep a few varied runs in the folder.

Add a unit test for the logic that builds each input.

## See also

- [Versioning and BLOCKED runs](../concepts/versioning-and-blocked.md)
- [Writing workflows](writing-workflows.md)
- [Event history](../concepts/event-history.md)
- [HTTP API: event history](../reference/http-api.md#28-get-the-event-history)
- [Folder structure](../reference/folder-structure.md)
