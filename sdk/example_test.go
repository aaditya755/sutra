package sutra_test

import (
	"context"
	"log"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

// A workflow that runs one activity, and a worker that serves both.
func ExampleExecuteActivity() {
	charge := func(ctx context.Context, orderID string) (string, error) {
		return "receipt-" + orderID, nil // call the payment provider here
	}
	order := func(ctx sutra.Context, orderID string) (string, error) {
		return sutra.ExecuteActivity[string](ctx, "Charge", orderID, sutra.ActivityOptions{
			StartToClose: 10 * time.Second,
			RetryPolicy:  &sutra.RetryPolicy{MaxAttempts: 5},
		}).Get(ctx)
	}

	c, err := sutra.NewClient(sutra.ClientOptions{URL: "http://localhost:7233", APIKey: "YOUR_API_KEY"})
	if err != nil {
		log.Fatal(err)
	}
	w := sutra.NewWorker(c, "orders", sutra.WorkerOptions{})
	sutra.RegisterWorkflow(w, "OrderWorkflow", order)
	sutra.RegisterActivity(w, "Charge", charge)
	w.Run(sutra.InterruptCh())
}

// A workflow that waits three days before it sends a reminder. The timer is
// stored on the server, so it survives restarts and deploys.
func ExampleSleep() {
	remind := func(ctx sutra.Context, customer string) (string, error) {
		if err := sutra.Sleep(ctx, 3*24*time.Hour); err != nil {
			return "", err // canceled while waiting
		}
		return sutra.ExecuteActivity[string](ctx, "SendReminder", customer, sutra.ActivityOptions{
			StartToClose: 30 * time.Second,
		}).Get(ctx)
	}

	send := func(ctx context.Context, customer string) (string, error) {
		return "reminded " + customer, nil // send the email here
	}

	c, err := sutra.NewClient(sutra.ClientOptions{URL: "http://localhost:7233", APIKey: "YOUR_API_KEY"})
	if err != nil {
		log.Fatal(err)
	}
	w := sutra.NewWorker(c, "reminders", sutra.WorkerOptions{})
	sutra.RegisterWorkflow(w, "RemindCustomer", remind)
	sutra.RegisterActivity(w, "SendReminder", send)
	w.Run(sutra.InterruptCh())
}

// A workflow that waits for a person to decide, and the call that sends the decision.
func ExampleGetSignalChannel() {
	approve := func(ctx sutra.Context, expenseID string) (string, error) {
		var decision string
		sutra.GetSignalChannel(ctx, "decision").Receive(ctx, &decision)
		return decision, nil
	}

	c, err := sutra.NewClient(sutra.ClientOptions{URL: "http://localhost:7233", APIKey: "YOUR_API_KEY"})
	if err != nil {
		log.Fatal(err)
	}
	w := sutra.NewWorker(c, "expenses", sutra.WorkerOptions{})
	sutra.RegisterWorkflow(w, "ApproveExpense", approve)
	w.Start()
	defer w.Stop()

	ctx := context.Background()
	// This run waits under the workflow ID "expense-42".
	run, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: "expense-42", Queue: "expenses"}, "ApproveExpense", "42")
	if err != nil {
		log.Panic(err)
	}
	// The same ID says which run receives the decision. Your app can send it from another process.
	if err := c.SignalWorkflow(ctx, run.ID, "decision", "approved"); err != nil {
		log.Panic(err)
	}
	var decision string
	if err := run.Get(ctx, &decision); err != nil {
		log.Panic(err)
	}
	log.Println(run.ID, "was", decision)
}
