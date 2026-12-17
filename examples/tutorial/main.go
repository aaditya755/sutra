// The finished program from the tutorial:
// https://debrajrout.github.io/sutra/guides/tutorial/
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

type Order struct {
	ID     string `json:"id"`
	Amount int    `json:"amount"`
}

// The workflow decides what happens next.
func OrderWorkflow(ctx sutra.Context, o Order) (string, error) {
	opts := sutra.ActivityOptions{StartToClose: 10 * time.Second}

	if sutra.GetVersion(ctx, "fraud-check", sutra.DefaultVersion, 1) == 1 {
		if _, err := sutra.ExecuteActivity[string](ctx, "CheckFraud", o, opts).Get(ctx); err != nil {
			return "", err
		}
	}

	receipt, err := sutra.ExecuteActivity[string](ctx, "Charge", o, opts).Get(ctx)
	if err != nil {
		return "", err
	}
	approved := false
	deadline := sutra.NewTimer(ctx, 24*time.Hour)
	sutra.NewSelector(ctx).
		AddReceive(sutra.GetSignalChannel(ctx, "approve"), func(ch sutra.SignalChannel) {
			ch.Receive(ctx, &approved)
		}).
		AddFuture(deadline, func() {}).
		Select(ctx)
	if !approved {
		return "not approved in time", nil
	}

	tracking, err := sutra.ExecuteActivity[string](ctx, "Ship", o, opts).Get(ctx)
	if err != nil {
		return "", err
	}
	return receipt + ", " + tracking, nil
}

// Activities do the real work.
func CheckFraud(ctx context.Context, o Order) (string, error) {
	fmt.Println("checking", o.ID)
	return "ok", nil
}

func Charge(ctx context.Context, o Order) (string, error) {
	fmt.Println("charging", o.ID, o.Amount)
	return "receipt-" + o.ID, nil
}

func Ship(ctx context.Context, o Order) (string, error) {
	attempt := sutra.GetActivityInfo(ctx).Attempt
	if attempt < 3 {
		fmt.Println("carrier is down, attempt", attempt)
		return "", fmt.Errorf("carrier is down")
	}
	fmt.Println("shipping", o.ID, "on attempt", attempt)
	return "TRK-" + o.ID, nil
}

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: go run . worker | start ORDER_ID | approve ORDER_ID")
	}
	c, err := sutra.NewClient(sutra.ClientOptions{
		URL:    "http://localhost:7233",
		APIKey: "sutra_local_dev_admin_key", // local demo key only
	})
	if err != nil {
		log.Fatal(err)
	}

	switch os.Args[1] {
	case "worker":
		w := sutra.NewWorker(c, "orders", sutra.WorkerOptions{})
		sutra.RegisterWorkflow(w, "OrderWorkflow", OrderWorkflow)
		sutra.RegisterActivity(w, "CheckFraud", CheckFraud)
		sutra.RegisterActivity(w, "Charge", Charge)
		sutra.RegisterActivity(w, "Ship", Ship)
		fmt.Println("worker is ready")
		w.Run(sutra.InterruptCh())
	case "start":
		id := os.Args[2]
		run, err := c.StartWorkflow(context.Background(),
			sutra.StartOptions{ID: id, Queue: "orders"},
			"OrderWorkflow", Order{ID: id, Amount: 499})
		if err != nil {
			log.Fatal(err)
		}
		var result string
		if err := run.Get(context.Background(), &result); err != nil {
			log.Fatal(err)
		}
		fmt.Println("done:", result)
	case "approve":
		if err := c.SignalWorkflow(context.Background(), os.Args[2], "approve", true); err != nil {
			log.Fatal(err)
		}
		fmt.Println("approved", os.Args[2])
	}
}
