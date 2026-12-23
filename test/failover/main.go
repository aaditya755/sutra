// Traffic runs only on the private Compose network. Each ID is submitted once
// through the SDK, which reuses the request ID across transport retries.
package main

import (
	"context"
	"fmt"
	sutra "github.com/debrajrout/sutra/sdk"
	"os"
	"strconv"
	"sync"
	"time"
)

func main() {
	n, e := strconv.Atoi(os.Getenv("SECONDS_TO_RUN"))
	if e != nil || (n != 1800 && n != 172800) || os.Getenv("SUTRA_API_KEY") == "" {
		panic("invalid trial configuration")
	}
	c, e := sutra.NewClient(sutra.ClientOptions{URL: "http://lb:7233", APIKey: os.Getenv("SUTRA_API_KEY"), RetryFor: 60 * time.Second})
	if e != nil {
		panic(e)
	}
	out, e := os.OpenFile("/out/starts.tsv", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		panic(e)
	}
	defer out.Close()
	var wg sync.WaitGroup
	pool := make(chan struct{}, 256)
	start := time.Now()
	for i := 1; i <= n*10; i++ {
		time.Sleep(time.Until(start.Add(time.Duration(i) * 100 * time.Millisecond)))
		pool <- struct{}{}
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			defer func() { <-pool }()
			id := fmt.Sprintf("ha-%06d", k)
			t := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
			defer cancel()
			r, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: id, RequestID: id, Queue: "trial"}, "ThreeStep", map[string]any{"sleep_ms": 200, "no_ledger": true})
			result := "UNKNOWN"
			if err == nil {
				result = r.RunID
			} else {
				fmt.Println(id, err)
			}
			if _, err := fmt.Fprintf(out, "%s\t%s\t%d\t%d\n", id, result, t.UnixMilli(), time.Since(t).Milliseconds()); err != nil {
				panic(err)
			}
		}(i)
	}
	wg.Wait()
	if err := out.Sync(); err != nil {
		panic(err)
	}
}
