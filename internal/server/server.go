// Package server wires everything together: database, engine, long-poll matcher,
// background loops (timers, reaper) and the HTTP server, with graceful shutdown.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	sapi "github.com/debrajrout/sutra/internal/api"
	"github.com/debrajrout/sutra/internal/archiver"
	"github.com/debrajrout/sutra/internal/auth"
	"github.com/debrajrout/sutra/internal/config"
	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/limits"
	"github.com/debrajrout/sutra/internal/matcher"
	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/payloadgc"
	"github.com/debrajrout/sutra/internal/reaper"
	"github.com/debrajrout/sutra/internal/safego"
	"github.com/debrajrout/sutra/internal/scheduler"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/supervisor"
	"github.com/debrajrout/sutra/internal/timers"
	"github.com/debrajrout/sutra/internal/tracing"
	"github.com/debrajrout/sutra/internal/ui"
	"github.com/debrajrout/sutra/internal/usage"
)

// Version is the server version for traces (set by cmd/sutra).
var Version = "dev"

// stallFor is the stall limit of a loop that wakes every interval: 3 minutes, or three
// intervals when the interval is configured longer, so a slow tick is never "stuck".
func stallFor(interval time.Duration) time.Duration { return max(3*time.Minute, 3*interval) }

// Run starts the server and blocks until ctx is canceled, then shuts down gracefully:
// it stops taking new requests, answers open long polls with "no task", and waits
// up to ShutdownGrace for in-flight requests.
//
// The HTTP server starts first, so /healthz (liveness) answers while migrations run or
// the database is briefly unreachable at start; /readyz and the API answer 503 until
// the server is ready. Background loops run under a supervisor (internal/supervisor):
// a loop that panics or returns is restarted, and a loop that stays stuck or keeps
// crashing makes /healthz return 503 and, after SUTRA_LOOP_FATAL_AFTER, ends the process.
func Run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	var drainOnce sync.Once
	draining := make(chan struct{}) // closed on shutdown: long polls return at once, other requests finish
	stopPolls := func() { drainOnce.Do(func() { close(draining) }) }

	sup := supervisor.New(supervisor.Options{DownAfter: cfg.LoopDownAfter, FatalAfter: cfg.LoopFatalAfter,
		OnEvent: func(e supervisor.Event) {
			if e.Kind == supervisor.EventPanic || e.Kind == supervisor.EventExited {
				metrics.LoopRestarts.WithLabelValues(e.Worker).Inc()
			}
		}})
	front := newFrontHandler(sup, draining)
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           logRequests(front, log),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	safego.Go("http-server", func() {
		log.Info("sutra server listening", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	})
	stopHTTP := func() {
		sctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownGrace)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil {
			// Grace ran out: close what is left. Writes are idempotent and results are
			// lease-checked, so clients retry safely.
			log.Warn("shutdown grace ran out; closing remaining connections", "err", err)
			srv.Close() //nolint:errcheck
		}
	}

	db, err := store.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns, cfg.DBNamespaceLockMaxConns)
	if err != nil {
		stopHTTP()
		return err
	}
	defer db.Close()
	// The database may be briefly unavailable at start (e.g. a Cloud SQL failover while
	// pods roll). Keep trying for a while instead of exiting, so Kubernetes does not
	// put the pod into a growing restart back-off. /healthz keeps answering meanwhile.
	if err := retryStartup(ctx, log, cfg.StartupDBWait, func() error { _, err := db.MigrateWith(ctx, store.MigrateOptions{Log: log}); return err }); err != nil {
		stopHTTP()
		return err
	}

	payloads, err := payload.New(ctx, cfg.GCSBucket, cfg.PayloadInlineMax, cfg.PayloadMax)
	if err != nil {
		stopHTTP()
		return err
	}
	payloads.Compress = cfg.PayloadCompression == payload.CompressionZstd
	defer payloads.Close()
	if cfg.GCSBucket == "" {
		log.Warn("SUTRA_GCS_BUCKET is not set: all payloads stay in Postgres (fine for dev, not for production)")
	}
	db.History = store.HistoryOptions{Off: cfg.HistoryOff, MaxAttemptEvents: cfg.HistoryMaxAttemptEvents}
	if cfg.StickyOn {
		db.StickyTimeout = cfg.StickyTimeout
		metrics.StickyEnabled.Set(1)
		log.Info("sticky workers on", "timeout", cfg.StickyTimeout)
	}
	eng := &engine.Engine{DB: db, Log: log, WorkflowTaskLease: cfg.WorkflowTaskLease, Payloads: payloads,
		UsageFlushInterval: cfg.UsageFlushInterval, Limits: &limits.Limiter{DB: db, CacheTTL: cfg.LimitsCacheTTL},
		PayloadConcurrency: cfg.PayloadConcurrency, Sticky: cfg.StickyOn, StageMaxBytes: cfg.StageMaxBytes}
	if cfg.TracingOn {
		shutdownTracing, err := tracing.Setup(ctx, Version, log)
		if err != nil {
			stopHTTP()
			return fmt.Errorf("tracing: %w", err)
		}
		defer func() {
			tctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := shutdownTracing(tctx); err != nil {
				log.Warn("flushing spans at shutdown failed", "error", err)
			}
		}()
	}
	m := matcher.New(db.Pool, log)
	checker := &auth.Checker{DB: db, Off: cfg.AuthOff, CacheTTL: cfg.AuthCacheTTL}
	if cfg.AuthOff {
		log.Warn("SUTRA_AUTH=off: every request is allowed without an API key (local dev only)")
	}
	if err := checker.Bootstrap(ctx, cfg.BootstrapAdminKey); err != nil {
		stopHTTP()
		return err
	}
	h := &sapi.Handler{Auth: checker, Engine: eng, Matcher: m, Log: log, PollTimeout: cfg.PollTimeout, PayloadMax: cfg.PayloadMax, Draining: draining}

	mux := http.NewServeMux()
	h.Routes(mux)
	poolMetrics := prometheus.NewRegistry()
	if cfg.BatchNotify {
		db.EnableBatchNotify()
		poolMetrics.MustRegister(metrics.Notifications(db.NotifyStats))
	}
	poolMetrics.MustRegister(metrics.DatabasePools(db.Pool.Stat, db.NamespaceLockPoolStat))
	scrape := promhttp.HandlerFor(prometheus.Gatherers{prometheus.DefaultGatherer, poolMetrics}, promhttp.HandlerOpts{})
	mux.Handle("GET /metrics", promhttp.InstrumentMetricHandler(poolMetrics, scrape))
	// Console at /sutra-con/. The API is also reachable at /sutra-con/api/..., so a
	// gateway only has to route one prefix (e.g. workflow.example.org/sutra-con/) to Sutra.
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

	// Background loops. StallAfter is how long a loop may go without a heartbeat
	// (supervisor.Beat) before it counts as stuck; it must be longer than one pass.
	bgCtx, stopBG := context.WithCancel(context.Background())
	gc := &payloadgc.Job{DB: db, Objects: payloads, Log: log, Config: payloadgc.Config{Mode: cfg.PayloadGC, Grace: cfg.PayloadGCGrace,
		Interval: cfg.PayloadGCInterval, Slice: cfg.PayloadGCSlice, Page: cfg.PayloadGCPage, PITRWindow: cfg.PITRWindow}}
	if !payloads.HasBucket() {
		gc.Config.Mode = payloadgc.ModeOff // no bucket, nothing to clean
	} else {
		safego.Go("soft-delete-check", func() { payloadgc.CheckSoftDelete(bgCtx, payloads, cfg.PITRWindow, log) })
	}
	var wg sync.WaitGroup
	if cfg.BatchNotify {
		sup.Go(bgCtx, &wg, supervisor.Spec{Name: "task-notifier", Run: func(c context.Context) { db.RunNotifier(c, log) }})
	}
	for _, spec := range []supervisor.Spec{
		{Name: "task-listener", Run: m.Listen}, // waits for NOTIFY; quiet for long stretches is normal
		{Name: "task-recheck", Run: m.RunRechecks, StallAfter: time.Minute},
		{Name: "delayed-wakeups", Run: m.RunDelayed, StallAfter: 2 * time.Minute},
		{Name: "timers", Run: func(c context.Context) { timers.Run(c, eng, cfg.TimerInterval, log) }, StallAfter: stallFor(cfg.TimerInterval)},
		{Name: "reaper", Run: func(c context.Context) { reaper.Run(c, eng, cfg.ReaperInterval, log) }, StallAfter: stallFor(cfg.ReaperInterval)},
		{Name: "scheduler", Run: func(c context.Context) { scheduler.Run(c, eng, cfg.SchedulerInterval, log) }, StallAfter: stallFor(cfg.SchedulerInterval)},
		{Name: "archiver", Run: func(c context.Context) { archiver.Run(c, eng, cfg.ArchiveInterval, log) }, StallAfter: 30 * time.Minute},
		{Name: "namespace-deletion", Run: eng.RunNamespaceDeletions, StallAfter: 30 * time.Minute},
		{Name: "bulk-operations", Run: func(c context.Context) { eng.RunBulkOperations(c, time.Second) }, StallAfter: 3 * time.Minute},
		{Name: "metrics", Run: func(c context.Context) { metrics.RunCollector(c, db, cfg.MetricsInterval, log) }, StallAfter: stallFor(cfg.MetricsInterval)},
		{Name: "usage-flush", Run: func(c context.Context) { usage.RunFlusher(c, db, cfg.UsageFlushInterval, log) }, StallAfter: stallFor(cfg.UsageFlushInterval)},
		{Name: "storage", Run: func(c context.Context) { usage.RunStorage(c, db, cfg.StorageInterval, log) }, StallAfter: 30 * time.Minute},
		{Name: "payload-gc", Run: gc.Run, StallAfter: cfg.PayloadGCSlice + 10*time.Minute},
	} {
		sup.Go(bgCtx, &wg, spec)
	}
	safego.Go("loop-health-watch", func() { watchLoops(bgCtx, sup, front, db.Ping, 5*time.Second) })

	// Ready: serve the full API. /readyz now checks the database too.
	front.ready(mux, db)
	log.Info("sutra server ready")

	var runErr error
	select {
	case runErr = <-errCh:
	case name := <-sup.Fatal():
		runErr = fmt.Errorf("background loop %q stayed unhealthy for %s; exiting so it is restarted", name, cfg.LoopFatalAfter)
		if !cfg.LoopFatalExit {
			log.Error("background loop unhealthy past the limit; SUTRA_LOOP_FATAL_EXIT=false, so the server keeps running", "loop", name)
			select {
			case runErr = <-errCh:
			case <-ctx.Done():
				runErr = nil
			}
		} else {
			log.Error("exiting: background loop unhealthy", "loop", name)
		}
	case <-ctx.Done():
	}
	// Shutdown order: close draining (long polls return now; /readyz says draining),
	// then srv.Shutdown stops accepting connections and waits for every other request
	// to finish. Requests are never cancelled by the shutdown itself, so a "start
	// workflow" in flight during a rolling deploy completes and gets its answer.
	log.Info("shutting down")
	stopPolls()
	stopHTTP()
	stopBG()
	waitLoops(&wg, sup, loopStopWait, log)
	// Write the last usage counts after every request has finished (RunFlusher has stopped).
	fctx, fcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer fcancel()
	if _, ferr := db.FlushUsage(fctx); ferr != nil {
		log.Warn("final usage flush failed; these counts are lost", "error", ferr, "pending", db.Usage.Pending())
	}
	return runErr
}

// loopStopWait is how long shutdown waits for the background loops to stop. A loop
// that is truly hung (the reason for a fatal exit) never stops; waiting for it would
// keep a broken process alive and lose the final usage flush.
const loopStopWait = 10 * time.Second

// waitLoops waits for the loops to stop, at most d; it logs the ones still running.
func waitLoops(wg *sync.WaitGroup, sup *supervisor.Supervisor, d time.Duration, log *slog.Logger) {
	done := make(chan struct{})
	safego.Go("wait-loops", func() { wg.Wait(); close(done) })
	select {
	case <-done:
	case <-time.After(d):
		var hung []string
		for _, l := range sup.Status() {
			if l.State != "restarting" && l.State != "finished" && !l.StartedAt.IsZero() {
				hung = append(hung, l.Name)
			}
		}
		log.Error("background loops did not stop in time; exiting without them", "waited", d, "loops", hung)
	}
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
