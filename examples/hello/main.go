// Example: a workflow with two activities, a durable sleep and a signal.
//
//	make dev
//	go run ./examples/hello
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

// OrderWorkflow charges an order, waits for approval (a signal), sleeps, then ships.
func OrderWorkflow(ctx sutra.Context, o Order) (string, error) {
	opts := sutra.ActivityOptions{StartToClose: 10 * time.Second,
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: 200 * time.Millisecond, MaxAttempts: 5}}

	receipt, err := sutra.ExecuteActivity[string](ctx, "Charge", o, opts).Get(ctx)
	if err != nil {
		return "", err
	}
	var approver string
	sutra.GetSignalChannel(ctx, "approve").Receive(ctx, &approver)

	sutra.Sleep(ctx, 2*time.Second) // durable: survives restarts

	tracking, err := sutra.ExecuteActivity[string](ctx, "Ship", o.ID, opts).Get(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s approved by %s, shipped %s", receipt, approver, tracking), nil
}

func Charge(ctx context.Context, o Order) (string, error) {
	return fmt.Sprintf("receipt-%s-%d", o.ID, o.Amount), nil
}

func Ship(ctx context.Context, id string) (string, error) {
	return "TRK-" + id, nil
}

func main() {
	url := os.Getenv("SUTRA_URL")
	if url == "" {
		url = "http://localhost:7233"
	}
	key := os.Getenv("SUTRA_API_KEY")
	if key == "" && url == "http://localhost:7233" {
		key = "sutra_local_dev_admin_key"
	}
	c, err := sutra.NewClient(sutra.ClientOptions{URL: url, APIKey: key})
	if err != nil {
		log.Fatal(err)
	}
	w := sutra.NewWorker(c, "orders", sutra.WorkerOptions{})
	sutra.RegisterWorkflow(w, "OrderWorkflow", OrderWorkflow)
	sutra.RegisterActivity(w, "Charge", Charge)
	sutra.RegisterActivity(w, "Ship", Ship)
	w.Start()
	defer w.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	id := fmt.Sprintf("order-%d", time.Now().UnixNano())
	run, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: id, Queue: "orders"}, "OrderWorkflow", Order{ID: id, Amount: 499})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("started", run.ID, run.RunID)
	time.Sleep(time.Second)
	if err := c.SignalWorkflow(ctx, id, "approve", "demo"); err != nil {
		log.Fatal(err)
	}
	var result string
	if err := run.Get(ctx, &result); err != nil {
		log.Fatal(err)
	}
	fmt.Println("result:", result)
}
