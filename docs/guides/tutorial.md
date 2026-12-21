# Tutorial: build an order app that survives a crash

You will write an order workflow in Go and then treat it badly: kill the worker, make the carrier fail, and change the code while an order is waiting. It takes about 20 minutes.

You need **Go 1.26** and a [running Sutra](getting-started.md#1-start-sutra) on port 7233. The [finished program](../../examples/tutorial/main.go) is in the repository.

## Part 1: write the workflow

Create a project:

```sh
mkdir shop && cd shop
go mod init shop
```

Save this as `main.go`:

```go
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

	receipt, err := sutra.ExecuteActivity[string](ctx, "Charge", o, opts).Get(ctx)
	if err != nil {
		return "", err
	}
	tracking, err := sutra.ExecuteActivity[string](ctx, "Ship", o, opts).Get(ctx)
	if err != nil {
		return "", err
	}
	return receipt + ", " + tracking, nil
}

// Activities do the real work.
func Charge(ctx context.Context, o Order) (string, error) {
	fmt.Println("charging", o.ID, o.Amount)
	return "receipt-" + o.ID, nil
}

func Ship(ctx context.Context, o Order) (string, error) {
	fmt.Println("shipping", o.ID)
	return "TRK-" + o.ID, nil
}

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: go run . worker | start ORDER_ID")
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
	}
}
```

The file has three kinds of code:

- **`OrderWorkflow`** decides what happens next. It never calls the outside world itself.
- **`Charge` and `Ship`** are activities. They do the work. Here they only print.
- **`main`** runs as a worker, or starts an order.

Get the SDK and start the worker:

```sh
go get github.com/debrajrout/sutra/sdk@v0.1.0-beta.4
go mod tidy
go run . worker
```

In a second terminal, start an order:

```sh
go run . start order-1
```

```text
done: receipt-order-1, TRK-order-1
```

The worker's terminal shows the two activities:

```text
worker is ready
charging order-1 499
shipping order-1
```

You have a working workflow. Now make it harder.

## Part 2: kill the worker

Orders should wait before they ship, and carriers fail. Make two changes.

In `OrderWorkflow`, add a wait between `Charge` and `Ship`:

```go
	fmt.Println("waiting 30 seconds before shipping")
	if err := sutra.Sleep(ctx, 30*time.Second); err != nil {
		return "", err
	}
```

Replace `Ship` with one that fails twice:

```go
func Ship(ctx context.Context, o Order) (string, error) {
	attempt := sutra.GetActivityInfo(ctx).Attempt
	if attempt < 3 {
		fmt.Println("carrier is down, attempt", attempt)
		return "", fmt.Errorf("carrier is down")
	}
	fmt.Println("shipping", o.ID, "on attempt", attempt)
	return "TRK-" + o.ID, nil
}
```

Build the program this time, so that you can kill it cleanly. Stop the old worker with Ctrl+C, then:

```sh
go build -o shop .
./shop worker
```

In the second terminal, start an order:

```sh
./shop start order-2
```

When the worker prints `waiting 30 seconds before shipping`, kill it from a third terminal. `-9` gives it no chance to clean up:

```sh
pkill -9 -f "shop worker"
```

Now start a new worker with `./shop worker` and wait:

```text
worker is ready
waiting 30 seconds before shipping
carrier is down, attempt 1
carrier is down, attempt 2
shipping order-2 on attempt 3
waiting 30 seconds before shipping
```

Look at what is **missing**: there is no `charging` line. The first worker charged the card, and that result was saved. The new worker did not do it again.

**Why is the "waiting" line printed more than once?** Each time there is something new to do, the worker runs the workflow function again from the top. Finished steps return their saved results, but a plain `fmt.Println` has no saved result, so it prints again. That is harmless for a print and would be a disaster for a payment. So real work belongs in activities.

You also wrote no retry code. A failed activity is tried again after 1 second, then 2, then 4. You can [change those numbers](../concepts/activities.md#retrypolicy).

## Part 3: wait for a person

Replace the 30-second wait with an approval that may take up to a day. In `OrderWorkflow`, put this where the sleep was:

```go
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
```

A **signal** is a message to a running workflow. A **selector** waits for whichever comes first, the approval or the deadline.

Add a command that sends the signal, after the `"start"` case in `main`:

```go
	case "approve":
		if err := c.SignalWorkflow(context.Background(), os.Args[2], "approve", true); err != nil {
			log.Fatal(err)
		}
		fmt.Println("approved", os.Args[2])
```

Build again, start the worker, and start an order:

```sh
go build -o shop .
./shop worker
```

```sh
./shop start order-3
```

The order now waits. **Stop the worker with Ctrl+C**, then approve the order while nothing is running:

```sh
./shop approve order-3
```

```text
approved order-3
```

Start the worker again. The approval was waiting in PostgreSQL, so the order ships:

```text
done: receipt-order-3, TRK-order-3
```

Before you go on, start one more order and leave it waiting. You need it for the last part.

```sh
./shop start order-4
```

## Part 4: change the code while an order waits

order-4 has been charged and is waiting for approval. Today the team wants a fraud check **before** the charge. What should happen to order-4?

First do it the wrong way, to see how Sutra protects you. Add a new activity:

```go
func CheckFraud(ctx context.Context, o Order) (string, error) {
	fmt.Println("checking", o.ID)
	return "ok", nil
}
```

Register it next to the others:

```go
		sutra.RegisterActivity(w, "CheckFraud", CheckFraud)
```

And call it at the top of the workflow, right after `opts`:

```go
	if _, err := sutra.ExecuteActivity[string](ctx, "CheckFraud", o, opts).Get(ctx); err != nil {
		return "", err
	}
```

Build, start the worker and run `./shop approve order-4`. The worker complains:

```text
WARN workflow task failed queue=orders workflow_id=order-4 type=NonDeterminism
  error="non-deterministic workflow: step 1: journal has activity \"Charge\" but code now calls activity \"CheckFraud\""
```

The journal says step 1 was `Charge`. The new code says step 1 is `CheckFraud`. Sutra will not guess, so order-4 is now **BLOCKED**. It has not failed, and nothing is lost. It waits for code that matches.

Now do it the right way. Wrap the new step in `GetVersion`:

```go
	if sutra.GetVersion(ctx, "fraud-check", sutra.DefaultVersion, 1) == 1 {
		if _, err := sutra.ExecuteActivity[string](ctx, "CheckFraud", o, opts).Get(ctx); err != nil {
			return "", err
		}
	}
```

New orders get version 1 and run the check. An order that already passed this point keeps the old path. Build, restart the worker, then start and approve a new order:

```sh
./shop start order-5
```

```sh
./shop approve order-5
```

```text
checking order-5
charging order-5 499
carrier is down, attempt 1
carrier is down, attempt 2
shipping order-5 on attempt 3
```

order-5 was checked. order-4 was not, and it finishes too. A blocked run is tried again on its own, with up to a minute between tries.

In a real project you would catch this before the deploy. [Replay testing](replay-testing.md) runs new code against the saved history of real orders in a normal Go test.

## What you learned

| You did | Sutra's word for it | Read more |
| --- | --- | --- |
| Killed a worker, and the charge was not repeated | Journal and replay | [Workflows and the journal](../concepts/workflows-and-journal.md) |
| Let a failing carrier be retried | Retry policy | [Activities](../concepts/activities.md) |
| Approved an order while nothing was running | Signals | [Signals](../concepts/signals.md) |
| Waited for the first of two things | Selector | [Select and cancel](../concepts/select-and-cancel.md) |
| Changed code under a waiting order | Versioning | [Versioning](../concepts/versioning-and-blocked.md) |

## Next

- Find your own problem in the [recipes](recipes.md).
- Split the API and the worker in [a real Go service](service-integration.md).
- Getting ready for real traffic? Use the [production checklist](production-checklist.md).
