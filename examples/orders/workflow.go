package main

import (
	"context"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

const queue = "orders-demo"
const workflow = "FulfillOrder"

// FulfillOrder makes decisions. Only Ship talks to the outside world.
func FulfillOrder(ctx sutra.Context, id string) (string, error) {
	sutra.SetState(ctx, "awaiting approval")
	deadline := sutra.NewTimer(ctx, 10*time.Minute)
	// If several events are ready, the first registered case wins.
	approved := false
	sutra.NewSelector(ctx).
		AddFuture(ctx.Done(), func() {}).
		AddFuture(deadline, func() {}).
		AddReceive(sutra.GetSignalChannel(ctx, "approve"), func(ch sutra.SignalChannel) {
			ch.Receive(ctx, &approved)
		}).Select(ctx)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !approved {
		return "expired or declined", nil
	}

	sutra.SetState(ctx, "shipping")
	return sutra.ExecuteActivity[string](ctx, "Ship", id, sutra.ActivityOptions{
		StartToClose:    5 * time.Second,
		ScheduleToClose: time.Minute,
		RetryPolicy:     &sutra.RetryPolicy{InitialInterval: time.Second, MaxAttempts: 3},
	}).Get(ctx)
}

// Ship simulates a carrier. A real request should use ctx and pass
// sutra.GetActivityInfo(ctx).IdempotencyKey to a carrier that deduplicates it.
func Ship(ctx context.Context, id string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "TRK-" + id, nil
}

func worker(c *sutra.Client) *sutra.Worker {
	w := sutra.NewWorker(c, queue, sutra.WorkerOptions{MaxConcurrentActivities: 8})
	sutra.RegisterWorkflow(w, workflow, FulfillOrder)
	sutra.RegisterActivity(w, "Ship", Ship)
	return w
}
