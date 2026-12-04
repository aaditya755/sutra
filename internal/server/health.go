package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/safego"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/supervisor"
)

// frontHandler answers health checks from the first moment the process runs, and
// serves the API once the server is ready.
//
//	/healthz  liveness: is the process itself working? 200 while starting and while
//	          every background loop is healthy; 503 when a loop is stuck or keeps
//	          crashing. It never checks the database, so a database outage does not
//	          make Kubernetes restart every pod (that would not fix anything).
//	/readyz   readiness: should this pod get traffic? 503 while starting, while
//	          shutting down, and when the database does not answer.
type frontHandler struct {
	sup      *supervisor.Supervisor
	draining <-chan struct{}
	api      atomic.Pointer[http.Handler]
	db       atomic.Pointer[store.DB]
	started  time.Time
	dbDown   atomic.Bool // the health watcher's last database ping failed
}

func newFrontHandler(sup *supervisor.Supervisor, draining <-chan struct{}) *frontHandler {
	return &frontHandler{sup: sup, draining: draining, started: time.Now()}
}

// ready switches from "starting" to serving the API.
func (f *frontHandler) ready(api http.Handler, db *store.DB) {
	f.db.Store(db)
	f.api.Store(&api)
}

type healthBody struct {
	Status   string                    `json:"status"` // starting | ok | unhealthy
	Since    time.Time                 `json:"since,omitzero"`
	Database string                    `json:"database,omitempty"` // "unreachable": loop stalls are not counted meanwhile
	Loops    []supervisor.WorkerStatus `json:"loops,omitempty"`
}

func (f *frontHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	api := f.api.Load()
	switch r.URL.Path {
	case "/healthz":
		f.healthz(w, api != nil)
		return
	case "/readyz":
		f.readyz(w, r, api != nil)
		return
	}
	if api == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "UNAVAILABLE", "message": "server is starting; retry"})
		return
	}
	(*api).ServeHTTP(w, r)
}

func (f *frontHandler) healthz(w http.ResponseWriter, ready bool) {
	if !ready {
		writeJSON(w, http.StatusOK, healthBody{Status: "starting", Since: f.started})
		return
	}
	loops := f.sup.Status()
	body := healthBody{Status: "ok", Loops: loops}
	if f.dbDown.Load() {
		body.Database = "unreachable"
	}
	code := http.StatusOK
	for _, l := range loops {
		if !l.Healthy {
			body.Status, code = "unhealthy", http.StatusServiceUnavailable
		}
	}
	writeJSON(w, code, body)
}

func (f *frontHandler) readyz(w http.ResponseWriter, r *http.Request, ready bool) {
	switch {
	case !ready:
		http.Error(w, "starting", http.StatusServiceUnavailable)
		return
	case isClosed(f.draining):
		http.Error(w, "draining", http.StatusServiceUnavailable)
		return
	}
	pctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := f.db.Load().Ping(pctx); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Write([]byte("ok")) //nolint:errcheck
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// watchLoops runs the supervisor's health checks (events, Fatal) and keeps the
// sutra_loop_healthy gauges up to date. It also pings the database: while that fails,
// loops waiting on it are not counted as stuck (a restart cannot fix a database), so
// a database outage never fails liveness or causes a fatal exit.
func watchLoops(ctx context.Context, sup *supervisor.Supervisor, f *frontHandler, ping func(context.Context) error, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		// One bad pass (a bug) must not end the watcher: no more Fatal, stale gauges.
		safego.Run("loop-health-watch", func() {
			pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := ping(pctx)
			cancel()
			if err != nil && ctx.Err() == nil {
				sup.ExcuseStalls()
			}
			if was := f.dbDown.Swap(err != nil); was != (err != nil) && ctx.Err() == nil {
				if err != nil {
					slog.Warn("database not answering; background loop stalls are not counted until it is back", "error", err)
				} else {
					slog.Info("database answering again")
				}
			}
			sup.Check()
			for _, l := range sup.Status() {
				v := 0.0
				if l.Healthy {
					v = 1
				}
				metrics.LoopHealthy.WithLabelValues(l.Name).Set(v)
			}
		})
	}
}
