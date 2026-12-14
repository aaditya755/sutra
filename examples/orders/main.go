// Local demonstration only. Add authentication and ownership checks before exposing these routes.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"regexp"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "api" && os.Args[1] != "worker") {
		log.Fatal("usage: orders api|worker")
	}
	opts := sutra.ClientOptions{
		URL:       os.Getenv("SUTRA_URL"),
		Namespace: os.Getenv("SUTRA_NAMESPACE"),
		APIKey:    os.Getenv("SUTRA_API_KEY"),
	}
	if opts.URL == "" || opts.APIKey == "" {
		log.Fatal("set SUTRA_URL and SUTRA_API_KEY")
	}
	c, err := sutra.NewClient(opts)
	if err != nil {
		log.Fatal(err)
	}
	if os.Args[1] == "worker" {
		worker(c).Run(sutra.InterruptCh())
		return
	}
	srv := &http.Server{Addr: "127.0.0.1:8088", Handler: routes(c), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second}
	stop := sutra.InterruptCh()
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Print(err)
	}
}

var validID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func routes(c *sutra.Client) http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, fn http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !validID.MatchString(r.PathValue("id")) {
				http.Error(w, "invalid order ID", 400)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			fn(w, r.WithContext(ctx))
		})
	}
	handle("POST /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		run, err := c.StartWorkflow(r.Context(), sutra.StartOptions{
			ID:               "order-" + id,
			Queue:            queue,
			RequestID:        "place-" + id,
			ReusePolicy:      api.ReuseRejectDuplicate,
			Tags:             map[string]any{"source": "orders-demo"},
			ExecutionTimeout: time.Hour,
		}, workflow, id)
		if err != nil {
			respondError(w, err)
			return
		}
		w.Header().Set("Location", "/orders/"+id)
		respond(w, http.StatusAccepted, run)
	})
	handle("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		run, err := c.Describe(r.Context(), "order-"+r.PathValue("id"), "")
		if err != nil {
			respondError(w, err)
			return
		}
		respond(w, http.StatusOK, map[string]any{
			"status":  run.Status,
			"blocked": run.Blocked,
			"state":   run.State,
			"result":  run.Result,
			"run_id":  run.RunID,
		})
	})
	handle("POST /orders/{id}/approve", func(w http.ResponseWriter, r *http.Request) {
		if err := c.SignalWorkflow(r.Context(), "order-"+r.PathValue("id"), "approve", true); err != nil {
			respondError(w, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	handle("POST /orders/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if err := c.CancelWorkflow(r.Context(), "order-"+r.PathValue("id"), "customer request"); err != nil {
			respondError(w, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	return mux
}

func respond(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Print(err)
	}
}

func respondError(w http.ResponseWriter, err error) {
	code := http.StatusBadGateway
	switch {
	case sutra.IsNotFound(err):
		code = http.StatusNotFound
	case sutra.IsAlreadyStarted(err):
		code = http.StatusConflict
	case sutra.IsNamespaceLimited(err):
		code = http.StatusTooManyRequests
	case errors.Is(err, context.DeadlineExceeded):
		code = http.StatusGatewayTimeout
	}
	http.Error(w, http.StatusText(code), code)
}
