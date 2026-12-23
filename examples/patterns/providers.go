package main

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	sutra "github.com/debrajrout/sutra/sdk"
)

// These are deterministic local fixtures. Only activities use I/O or shared state.
// Real providers need durable deduplication across process and machine failures.
type fixtures struct {
	mu         sync.Mutex
	receipts   map[string]string
	held       map[string]bool
	deliveries map[string]int
}

func (f *fixtures) charge(ctx context.Context, id string) (string, error) {
	key := sutra.GetActivityInfo(ctx).IdempotencyKey
	f.mu.Lock()
	defer f.mu.Unlock()
	if key == "" {
		return "", errors.New("missing payment key")
	}
	if receipt, ok := f.receipts[key]; ok {
		return receipt, nil
	}
	f.receipts[key] = "receipt-" + id
	return "", errors.New("simulated lost response after charge")
}

func (f *fixtures) reserve(_ context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held[id] = true
	return id, nil
}

func (f *fixtures) release(_ context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.held, id)
	return "released", nil
}

func (f *fixtures) receive(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		w.WriteHeader(400)
		return
	}
	f.deliveries[key]++
	if f.deliveries[key] == 1 {
		w.WriteHeader(503)
		return
	}
	w.WriteHeader(204)
}

func deliverTo(endpoint string) func(context.Context, string) (string, error) {
	return func(ctx context.Context, id string) (string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(id))
		if err != nil {
			return "", err
		}
		req.Header.Set("Idempotency-Key", sutra.GetActivityInfo(ctx).IdempotencyKey)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		if res.StatusCode >= 500 || res.StatusCode == 429 {
			return "", fmt.Errorf("temporary HTTP %d", res.StatusCode)
		}
		if res.StatusCode >= 400 {
			return "rejected", nil
		}
		return "delivered", nil
	}
}

func countRows(_ context.Context, name string) (int, error) {
	files := map[string]string{"demo-a.csv": "id,qty\n1,2\n2,5\n", "demo-b.csv": "id,qty\n3,1\n"}
	data, ok := files[name]
	if !ok {
		return 0, errors.New("unknown file")
	}
	rows, err := csv.NewReader(strings.NewReader(data)).ReadAll()
	if err != nil {
		return 0, err
	}
	return len(rows) - 1, nil
}

func (f *fixtures) register(w *sutra.Worker) func() {
	endpoint := httptest.NewServer(http.HandlerFunc(f.receive))
	sutra.RegisterActivity(w, "Charge", f.charge)
	sutra.RegisterActivity(w, "Deliver", deliverTo(endpoint.URL))
	sutra.RegisterActivity(w, "Reserve", f.reserve)
	sutra.RegisterActivity(w, "Confirm", func(context.Context, string) (bool, error) { return false, nil })
	sutra.RegisterActivity(w, "Release", f.release)
	sutra.RegisterActivity(w, "Draft", func(_ context.Context, ticket string) (string, error) { return "follow up on " + ticket, nil })
	sutra.RegisterActivity(w, "CountRows", countRows)
	return endpoint.Close
}
