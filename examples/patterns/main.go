// Run these demonstrations only against a disposable Sutra installation.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

func main() {
	if err := demo(); err != nil {
		log.Fatal(err)
	}
}

func demo() error {
	choice := "all"
	if len(os.Args) > 1 {
		choice = os.Args[1]
	}
	cases := []struct{ name, want string }{
		{"payment", "receipt-demo"}, {"webhook", "delivered"}, {"saga", "released"},
		{"review", "approved: follow up on demo"}, {"batch", "3 rows"},
	}
	endpoint := os.Getenv("SUTRA_URL")
	if endpoint == "" {
		endpoint = "http://localhost:7233"
	}
	key := os.Getenv("SUTRA_API_KEY")
	if key == "" && endpoint == "http://localhost:7233" {
		key = "sutra_local_dev_admin_key"
	}
	if key == "" {
		return fmt.Errorf("set SUTRA_API_KEY for the disposable server")
	}
	c, err := sutra.NewClient(sutra.ClientOptions{URL: endpoint, APIKey: key})
	if err != nil {
		return err
	}
	queue := fmt.Sprintf("patterns-%d", time.Now().UnixNano())
	w := sutra.NewWorker(c, queue, sutra.WorkerOptions{})
	sutra.RegisterWorkflow(w, "payment", payment)
	sutra.RegisterWorkflow(w, "webhook", webhook)
	sutra.RegisterWorkflow(w, "saga", saga)
	sutra.RegisterWorkflow(w, "review", review)
	sutra.RegisterWorkflow(w, "batch", batch)
	f := &fixtures{receipts: map[string]string{}, held: map[string]bool{}, deliveries: map[string]int{}}
	closeProvider := f.register(w)
	defer closeProvider()
	w.Start()
	defer w.Stop()
	ran := false
	for _, tc := range cases {
		if choice != "all" && choice != tc.name {
			continue
		}
		ran = true
		got, err := run(c, queue, tc.name)
		if err != nil {
			return fmt.Errorf("%s: %w", tc.name, err)
		}
		if got != tc.want {
			return fmt.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		fmt.Printf("%s -> %s\n", tc.name, got)
	}
	if !ran {
		return fmt.Errorf("choose payment, webhook, saga, review, batch or all")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if (choice == "all" || choice == "payment") && len(f.receipts) != 1 {
		return fmt.Errorf("expected one receipt")
	}
	if len(f.held) != 0 {
		return fmt.Errorf("reservation still held")
	}
	if choice == "all" || choice == "webhook" {
		if len(f.deliveries) != 1 {
			return fmt.Errorf("expected one webhook key")
		}
		for _, n := range f.deliveries {
			if n != 2 {
				return fmt.Errorf("expected two webhook attempts, got %d", n)
			}
		}
	}
	return nil
}

func run(c *sutra.Client, queue, name string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	id := queue + "-" + name
	r, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: id, RequestID: id, Queue: queue, ExecutionTimeout: 2 * time.Minute}, name, "demo")
	if err != nil {
		return "", err
	}
	fmt.Println(name, r.ID, r.RunID)
	if name == "review" {
		// Simulate a human who waits for the draft to be ready.
		for {
			info, err := c.Describe(ctx, id, r.RunID)
			if err != nil {
				return "", err
			}
			if string(info.State) == `"awaiting review"` {
				break
			}
			if info.Status != api.StatusRunning && info.Status != api.StatusQueued {
				return "", fmt.Errorf("review closed before approval")
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
		}
		if err := c.SignalWorkflow(ctx, id, "review", true); err != nil {
			return "", err
		}
	}
	var result string
	err = r.Get(ctx, &result)
	return result, err
}
