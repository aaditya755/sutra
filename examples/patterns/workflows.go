package main

import (
	"fmt"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

func options() sutra.ActivityOptions {
	return sutra.ActivityOptions{StartToClose: 5 * time.Second, ScheduleToClose: 30 * time.Second,
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: 250 * time.Millisecond, MaxAttempts: 3}}
}

// payment loses the first receipt after the provider accepts the charge.
// The provider must recognize the same key on the next attempt.
func payment(ctx sutra.Context, id string) (string, error) {
	return sutra.ExecuteActivity[string](ctx, "Charge", id, options()).Get(ctx)
}

// webhook retries temporary outages. A permanent rejection is a business result.
func webhook(ctx sutra.Context, id string) (string, error) {
	return sutra.ExecuteActivity[string](ctx, "Deliver", id, options()).Get(ctx)
}

// saga compensates a confirmed reservation after a definitive cancellation.
// An ambiguous supplier timeout would need reconciliation before release.
func saga(ctx sutra.Context, id string) (string, error) {
	reservation, err := sutra.ExecuteActivity[string](ctx, "Reserve", id, options()).Get(ctx)
	if err != nil {
		return "", err
	}
	accepted, err := sutra.ExecuteActivity[bool](ctx, "Confirm", id, options()).Get(ctx)
	if err != nil {
		return "", err
	}
	if accepted {
		return "confirmed", nil
	}
	return sutra.ExecuteActivity[string](ctx, "Release", reservation, options()).Get(ctx)
}

// review checkpoints a model result before waiting for a human. The model
// activity never has authority to approve or send a reply.
func review(ctx sutra.Context, ticket string) (string, error) {
	draft, err := sutra.ExecuteActivity[string](ctx, "Draft", ticket, options()).Get(ctx)
	if err != nil {
		return "", err
	}
	sutra.SetState(ctx, "awaiting review")
	decision := "expired"
	timer := sutra.NewTimer(ctx, time.Minute)
	sutra.NewSelector(ctx).
		AddFuture(ctx.Done(), func() {}).
		AddFuture(timer, func() {}).
		AddReceive(sutra.GetSignalChannel(ctx, "review"), func(ch sutra.SignalChannel) {
			var approved bool
			ch.Receive(ctx, &approved)
			if approved {
				decision = "approved: " + draft
			} else {
				decision = "rejected"
			}
		}).Select(ctx)
	return decision, ctx.Err()
}

// batch runs two file checks in parallel and combines them in input order.
func batch(ctx sutra.Context, id string) (string, error) {
	a := sutra.ExecuteActivity[int](ctx, "CountRows", id+"-a.csv", options())
	b := sutra.ExecuteActivity[int](ctx, "CountRows", id+"-b.csv", options())
	x, err := a.Get(ctx)
	if err != nil {
		return "", err
	}
	y, err := b.Get(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d rows", x+y), nil
}
