# Recipes

Find your problem, copy the workflow, change the names. Each recipe shows the workflow part. The activities it names are your own Go functions, and you [register both on a worker](../concepts/queues-workers-leases.md#how-to-use-it).

The recipes share these imports and types:

```go
import (
	"errors"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

type Order struct {
	ID     string `json:"id"`
	Amount int    `json:"amount"`
}

var opts = sutra.ActivityOptions{StartToClose: 30 * time.Second}
```

## Retry a call until it works

The payment provider is sometimes down. Try up to five times, but stop at once if the card is declined, because trying again will not help.

```go
func PayOrder(ctx sutra.Context, o Order) (string, error) {
	return sutra.ExecuteActivity[string](ctx, "Charge", o, sutra.ActivityOptions{
		StartToClose: 10 * time.Second,
		RetryPolicy: &sutra.RetryPolicy{
			InitialInterval:   time.Second,
			MaxAttempts:       5,
			NonRetryableTypes: []string{"CardDeclined"},
		},
	}).Get(ctx)
}
```

In the activity, name the error so that the policy can recognise it: `return "", sutra.NewError("CardDeclined", "bank said no")`.

More: [activities and retries](../concepts/activities.md).

## Wait for a person, with a deadline

A manager has two days to decide. No answer counts as no.

```go
func ApproveExpense(ctx sutra.Context, o Order) (string, error) {
	approved := false
	deadline := sutra.NewTimer(ctx, 48*time.Hour)
	sutra.NewSelector(ctx).
		AddReceive(sutra.GetSignalChannel(ctx, "decision"), func(ch sutra.SignalChannel) {
			ch.Receive(ctx, &approved)
		}).
		AddFuture(deadline, func() {}).
		Select(ctx)
	if !approved {
		return "rejected", nil
	}
	return sutra.ExecuteActivity[string](ctx, "PayExpense", o, opts).Get(ctx)
}
```

Your app answers with `c.SignalWorkflow(ctx, id, "decision", true)`.

More: [signals](../concepts/signals.md) and [select](../concepts/select-and-cancel.md).

## Wait three days, then remind someone

The wait is a row in PostgreSQL, so deploys and restarts do not matter.

```go
func RemindCustomer(ctx sutra.Context, o Order) (string, error) {
	if err := sutra.Sleep(ctx, 3*24*time.Hour); err != nil {
		return "", err // canceled while waiting
	}
	return sutra.ExecuteActivity[string](ctx, "SendReminder", o, opts).Get(ctx)
}
```

More: [timers](../concepts/timers.md).

## Wait for a slow job in another service

You ask a video service for an export. It says "started" and leaves you to check until it is finished. Ask once a minute, and give up after two hours.

```go
func ExportVideo(ctx sutra.Context, video string) (string, error) {
	deadline := sutra.Now(ctx).Add(2 * time.Hour)
	limited := opts
	limited.RetryPolicy = &sutra.RetryPolicy{MaxAttempts: 5}
	limited.ScheduleToClose = 2 * time.Hour
	job, err := sutra.ExecuteActivity[string](ctx, "StartExport", video, limited).Get(ctx)
	if err != nil {
		return "", exportError(err)
	}
	for {
		left := deadline.Sub(sutra.Now(ctx))
		if left <= 0 {
			break
		}
		if err := sutra.Sleep(ctx, min(time.Minute, left)); err != nil {
			return "", err // canceled while waiting
		}
		left = deadline.Sub(sutra.Now(ctx))
		if left <= 0 {
			break // the time ran out during the sleep, so do not ask again
		}
		limited.ScheduleToClose = left
		url, err := sutra.ExecuteActivity[string](ctx, "CheckExport", job, limited).Get(ctx)
		if err != nil {
			return "", exportError(err)
		}
		if url != "" {
			return url, nil
		}
	}
	return "", sutra.NewError("ExportTimeout", "the export did not finish in two hours")
}

// An activity that runs out of time counts as an export timeout too.
func exportError(err error) error {
	var e *sutra.Error
	if errors.As(err, &e) && e.Type == "ScheduleToCloseTimeout" {
		return sutra.NewError("ExportTimeout", "the export did not finish in two hours")
	}
	return err
}
```

`CheckExport` returns an empty string while the job is still running, and an error only when something is wrong.

The two hours start when the workflow first runs, before `StartExport`. `ScheduleToClose` gives each activity only the time that is left, and that includes waiting for a free worker and retries. For the last check this means:

| The last check | The workflow |
|---|---|
| Finishes in time with a URL | Returns the URL, even if the workflow itself resumes a little later |
| Finishes in time without a URL | Sleeps for the time that is left, then fails with `ExportTimeout` |
| Fails with too little time left for another try | Fails with that error |
| Is still queued or running when the time runs out | Fails with `ExportTimeout`. The server rejects a result that arrives later |

A retry can call `StartExport` twice, so send the [idempotency key](../concepts/activities.md#idempotency) to the other service if it accepts one. The other service may still finish the export after the workflow gives up.

More: [timers](../concepts/timers.md) and [activities and retries](../concepts/activities.md).

## Undo earlier steps when a later one fails

Book a flight, then a hotel. If the hotel fails, cancel the flight. Some people call this a saga.

```go
func BookTrip(ctx sutra.Context, o Order) (string, error) {
	flight, err := sutra.ExecuteActivity[string](ctx, "BookFlight", o, opts).Get(ctx)
	if err != nil {
		return "", err
	}
	limited := opts
	limited.RetryPolicy = &sutra.RetryPolicy{MaxAttempts: 3}
	hotel, err := sutra.ExecuteActivity[string](ctx, "BookHotel", o, limited).Get(ctx)
	if err != nil {
		// This context still works if the trip itself was canceled.
		undo := sutra.NewDisconnectedContext(ctx)
		_, undoErr := sutra.ExecuteActivity[string](undo, "CancelFlight", flight, opts).Get(undo)
		return "", errors.Join(err, undoErr)
	}
	return flight + " and " + hotel, nil
}
```

Set `MaxAttempts` on the step that may fail. Without it, the step is retried forever and the undo never runs.

More: [cancel and clean up](../concepts/cancel-terminate-continue-as-new.md#cancel-a-workflow).

## Do many things at once

Resize 200 photos, ten at a time. Start a group, wait for all of it, then start the next group.

```go
func ResizePhotos(ctx sutra.Context, photos []string) (int, error) {
	done := 0
	for len(photos) > 0 {
		group := photos[:min(10, len(photos))]
		photos = photos[len(group):]

		var running []sutra.Future[string]
		for _, photo := range group {
			running = append(running, sutra.ExecuteActivity[string](ctx, "Resize", photo, opts))
		}
		for _, result := range running {
			if _, err := result.Get(ctx); err != nil {
				return done, err
			}
			done++
		}
	}
	return done, nil
}
```

To protect a slow service from all your workflows together, put a [queue limit](../concepts/concurrency-and-queue-limits.md#queue-limits) on its activities.

## Run something every night

A schedule starts a workflow for you. Create it once, from any program.

```go
func CreateNightlyReport(ctx context.Context, c *sutra.Client) error {
	_, err := c.CreateSchedule(ctx, api.Schedule{
		ID:   "nightly-report",
		Spec: api.ScheduleSpec{Cron: "0 2 * * *", Timezone: "Asia/Kolkata"},
		Action: api.ScheduleAction{
			WorkflowType: "NightlyReport",
			Queue:        "reports",
		},
	})
	return err
}
```

This one also needs `context` and `github.com/debrajrout/sutra/sdk/api`. If last night's run is still going, the new one is skipped. You can [choose another rule](../concepts/schedules.md#overlap-what-happens-when-a-fire-comes-and-the-last-run-is-still-open).

## Handle an event that may arrive first

A payment webhook can arrive before your own code has started the order. `SignalWithStart` starts the workflow if needed and delivers the message, in one step.

```go
func OnPaymentWebhook(ctx context.Context, c *sutra.Client, eventID string, o Order) error {
	_, err := c.SignalWithStart(ctx, sutra.StartOptions{
		ID:        "order-" + o.ID,
		Queue:     "orders",
		RequestID: eventID, // the same event sent twice counts once
	}, "OrderWorkflow", o, "paid", eventID)
	return err
}
```

More: [signal-with-start](../concepts/signal-with-start.md).

## Import a huge file without starting over

A two-hour import crashes after 90 minutes. Report progress as you go, and the next attempt continues from there. This is an activity, not a workflow.

```go
func ImportRows(ctx context.Context, rows int) (int, error) {
	done := 0
	sutra.HeartbeatDetails(ctx, &done) // where the last attempt stopped
	for ; done < rows; done++ {
		if err := ctx.Err(); err != nil {
			return done, err
		}
		if err := importRow(ctx, done); err != nil {
			return done, err
		}
		sutra.RecordHeartbeat(ctx, done+1)
	}
	return done, nil
}
```

Call it with `HeartbeatTimeout: 30 * time.Second`. A few rows since the last saved heartbeat can run again, so make `importRow` safe to repeat.

More: [heartbeats](../concepts/activities.md#heartbeats).

## Chain slow AI calls

Each answer costs money and takes a while. Make every call its own activity, and a crash in step two does not pay for step one again.

```go
func SummarizeCall(ctx sutra.Context, recording string) (string, error) {
	slow := sutra.ActivityOptions{
		StartToClose: 5 * time.Minute,
		RetryPolicy:  &sutra.RetryPolicy{InitialInterval: 5 * time.Second, MaxAttempts: 4},
	}
	transcript, err := sutra.ExecuteActivity[string](ctx, "Transcribe", recording, slow).Get(ctx)
	if err != nil {
		return "", err
	}
	return sutra.ExecuteActivity[string](ctx, "Summarize", transcript, slow).Get(ctx)
}
```

For long texts, save the text in your own storage and [pass its ID](../concepts/payloads-and-gcs.md).

## Keep a workflow running forever

A subscription bills every month for years. Start a fresh run each month, so the list of saved steps stays short.

```go
type Subscription struct {
	Customer string `json:"customer"`
	Month    int    `json:"month"`
}

func BillMonthly(ctx sutra.Context, s Subscription) (string, error) {
	if _, err := sutra.ExecuteActivity[string](ctx, "Bill", s, opts).Get(ctx); err != nil {
		return "", err
	}
	if err := sutra.Sleep(ctx, 30*24*time.Hour); err != nil {
		return "", err // the customer canceled
	}
	s.Month++
	return "", sutra.NewContinueAsNewError(ctx, s)
}
```

The workflow ID stays the same, so `c.CancelWorkflow(ctx, "sub-acme", "customer left")` always reaches the current month.

More: [continue-as-new](../concepts/cancel-terminate-continue-as-new.md#continue-as-new).
