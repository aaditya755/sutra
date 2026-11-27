// Package server wires everything together: database, engine, long-poll matcher,
// background loops (timers, reaper) and the HTTP server, with graceful shutdown.
package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	sapi "github.com/debrajrout/sutra/internal/api"
	"github.com/debrajrout/sutra/internal/archiver"
	"github.com/debrajrout/sutra/internal/auth"
	"github.com/debrajrout/sutra/internal/config"
	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/matcher"
	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/reaper"
	"github.com/debrajrout/sutra/internal/scheduler"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/timers"
	"github.com/debrajrout/sutra/internal/ui"
	"github.com/debrajrout/sutra/internal/usage"
)

// Run starts the server and blocks until ctx is canceled, then shuts down gracefully:
// it stops taking new requests, answers open long polls with "no task", and waits
// up to ShutdownGrace for in-flight requests.
func Run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	db, err := store.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return err
	}
	defer db.Close()
	// The database may be briefly unavailable at start (e.g. a Cloud SQL failover while
	// pods roll). Keep trying for a while instead of exiting, so Kubernetes does not
	// put the pod into a growing restart back-off.
	if err := retryStartup(ctx, log, cfg.StartupDBWait, func() error { _, err := db.Migrate(ctx); return err }); err != nil {
		return err
	}

	payloads, err := payload.New(ctx, cfg.GCSBucket, cfg.PayloadInlineMax, cfg.PayloadMax)
	if err != nil {
		return err
	}
	defer payloads.Close()
	if cfg.GCSBucket == "" {
		log.Warn("SUTRA_GCS_BUCKET is not set: all payloads stay in Postgres (fine for dev, not for production)")
	}
	db.History = store.HistoryOptions{Off: cfg.HistoryOff, MaxAttemptEvents: cfg.HistoryMaxAttemptEvents}
	eng := &engine.Engine{DB: db, Log: log, WorkflowTaskLease: cfg.WorkflowTaskLease, Payloads: payloads,
		UsageFlushInterval: cfg.UsageFlushInterval}
	m := matcher.New(db.Pool, log)
	checker := &auth.Checker{DB: db, Off: cfg.AuthOff, CacheTTL: cfg.AuthCacheTTL}
	if cfg.AuthOff {
		log.Warn("SUTRA_AUTH=off: every request is allowed without an API key (local dev only)")
	}
	if err := checker.Bootstrap(ctx, cfg.BootstrapAdminKey); err != nil {
		return err
	}
	// draining is closed on shutdown: long polls return at once, other requests finish.
	draining := make(chan struct{})
	h := &sapi.Handler{Auth: checker, Engine: eng, Matcher: m, Log: log, PollTimeout: cfg.PollTimeout, PayloadMax: cfg.PayloadMax, Draining: draining}

	mux := http.NewServeMux()
	h.Routes(mux)
	mux.Handle("GET /metrics", promhttp.Handler())
	// Console at /sutra-con/. The API is also reachable at /sutra-con/api/..., so a
	// gateway only has to route one prefix (e.g. example.com/sutra-con/) to Sutra.
	// Same handlers, same API-key checks: only the path prefix differs.
	mux.Handle(ui.BasePath+"/api/", http.StripPrefix(ui.BasePath, mux))
	mux.Handle(ui.BasePath+"/", ui.Handler())
	mux.Handle("GET /{$}", http.RedirectHandler(ui.BasePath+"/", http.StatusFound))
	// Old console links (/ui/...) still work.
	mux.HandleFunc("GET /ui/", func(w http.ResponseWriter, r *http.Request) {
		target := ui.BasePath + strings.TrimPrefix(r.URL.Path, "/ui")
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }) //nolint:errcheck
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		pctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := db.Ping(pctx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok")) //nolint:errcheck
	})

	// Shutdown order: close draining (long polls return now), then srv.Shutdown stops
	// accepting connections and waits for every other request to finish. Requests are
	// never cancelled by the shutdown itself, so a "start workflow" in flight during a
	// rolling deploy completes and gets its answer.
	var drainOnce sync.Once
	stopPolls := func() { drainOnce.Do(func() { close(draining) }) }
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           logRequests(mux, log),
		ReadHeaderTimeout: 10 * time.Second,
	}

	bgCtx, stopBG := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for _, loop := range []func(context.Context){
		m.Listen,
		func(c context.Context) { timers.Run(c, eng, cfg.TimerInterval, log) },
		func(c context.Context) { reaper.Run(c, eng, cfg.ReaperInterval, log) },
		func(c context.Context) { scheduler.Run(c, eng, cfg.SchedulerInterval, log) },
		func(c context.Context) { archiver.Run(c, eng, cfg.ArchiveInterval, log) },
		eng.RunNamespaceDeletions,
		func(c context.Context) { eng.RunBulkOperations(c, time.Second) }, // bulk cancel/terminate/signal (engine/bulk.go)
		func(c context.Context) { metrics.RunCollector(c, db, cfg.MetricsInterval, log) },
		func(c context.Context) { usage.RunFlusher(c, db, cfg.UsageFlushInterval, log) },
		func(c context.Context) { usage.RunStorage(c, db, cfg.StorageInterval, log) },
	} {
		wg.Add(1)
		go func() { defer wg.Done(); loop(bgCtx) }()
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("sutra server listening", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		stopPolls()
		stopBG()
		wg.Wait()
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	stopPolls()
	sctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownGrace)
	defer cancel()
	err = srv.Shutdown(sctx)
	if err != nil {
		// Grace ran out: close what is left. Writes are idempotent and results are
		// lease-checked, so clients retry safely.
		log.Warn("shutdown grace ran out; closing remaining connections", "err", err)
		srv.Close() //nolint:errcheck
	}
	stopBG()
	wg.Wait()
	// Write the last usage counts after every request has finished (RunFlusher has stopped).
	fctx, fcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer fcancel()
	if _, ferr := db.FlushUsage(fctx); ferr != nil {
		log.Warn("final usage flush failed; these counts are lost", "error", ferr, "pending", db.Usage.Pending())
	}
	return err
}

func logRequests(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		if sw.status >= 500 {
			log.Warn("request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "took", time.Since(start))
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) { s.status = code; s.ResponseWriter.WriteHeader(code) }

// retryStartup runs fn until it succeeds, ctx ends, or wait has passed, sleeping
// 1s, 2s, 4s ... (at most 10s) between tries.
func retryStartup(ctx context.Context, log *slog.Logger, wait time.Duration, fn func() error) error {
	deadline := time.Now().Add(wait)
	delay := time.Second
	for {
		err := fn()
		if err == nil || ctx.Err() != nil || time.Now().Add(delay).After(deadline) {
			return err
		}
		log.Warn("database not ready at start; retrying", "error", err, "retry_in", delay)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay = min(delay*2, 10*time.Second)
	}
}
