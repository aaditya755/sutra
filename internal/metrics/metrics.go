// Package metrics defines Sutra's Prometheus metrics. Counters are per replica
// (sum them); gauges from the database are the same on every replica (use max).
// Reference: docs/reference/metrics.md. Alert rules: deploy/prometheus/sutra-alerts.yml.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	HTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_http_requests_total", Help: "API requests by route and status code."}, []string{"route", "code"})
	HTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "sutra_http_request_duration_seconds", Help: "API request time (long polls excluded).",
		Buckets: []float64{.001, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5}}, []string{"route"})

	WorkflowStartDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "sutra_workflow_start_duration_seconds",
		Help:    "Workflow start execution time after authorization and request decoding, by outcome.",
		Buckets: []float64{.001, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
	}, []string{"result"})
	WorkflowStartTransactionDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "sutra_workflow_start_transaction_duration_seconds",
		Help:    "Time spent on the workflow start transaction, including connection acquisition and retries.",
		Buckets: []float64{.001, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
	})
	WorkflowPollResponseBytes = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "sutra_workflow_poll_response_bytes",
		Help:    "Uncompressed JSON body bytes for workflow task responses successfully written by the server.",
		Buckets: prometheus.ExponentialBuckets(512, 2, 16),
	}, []string{"format"})
	WorkflowPollPrepareDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "sutra_workflow_poll_prepare_duration_seconds",
		Help:    "Server preparation time by phase for workflow task responses successfully written by the server.",
		Buckets: []float64{.00025, .0005, .001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
	}, []string{"format", "phase"})

	TasksClaimed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_tasks_claimed_total", Help: "Tasks handed to workers."}, []string{"kind"})
	WorkflowTasks = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_workflow_tasks_total", Help: "Workflow tasks finished, by result (completed, or the failure type)."}, []string{"result"})
	Activities = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_activity_attempts_total", Help: "Activity attempts finished: completed, retried, failed, canceled."}, []string{"result"})
	LeasesExpired = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_leases_expired_total", Help: "Tasks whose worker died or stalled (lease ran out)."}, []string{"kind"})
	LeaseLost = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_stale_results_rejected_total", Help: "Results rejected because the worker no longer held the lease (zombie workers)."})
	TimersFired = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_timers_fired_total", Help: "Durable timers fired."})
	RunsClosed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_runs_closed_total", Help: "Runs closed, by final status."}, []string{"status"})
	ScheduleFires = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_schedule_runs_started_total", Help: "Runs started by schedules."})
	Archived = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_archived_runs_total", Help: "Closed runs moved out of Postgres after retention."}, []string{"result"})
	ArchiverLastSuccess = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_archiver_last_success_timestamp_seconds", Help: "When the archiver last finished a pass without errors."})

	BackfillRunsStarted = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_backfill_runs_started_total", Help: "Runs started by schedule backfills."})
	RunsTimedOut = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_runs_timed_out_total", Help: "Runs closed because they passed their execution or run timeout."})
	DeadlineLag = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_deadline_lag_seconds", Help: "How late the most overdue open run past its deadline is."})
	Panics = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_panics_total", Help: "Panics recovered (the process kept running), by where they happened."}, []string{"where"})
	LoopRestarts = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_loop_restarts_total", Help: "Background loops restarted after a panic or an unexpected return."}, []string{"loop"})
	LoopHealthy = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_loop_healthy", Help: "1 if the background loop is healthy, 0 if it is stuck or crash-looping."}, []string{"loop"})
	UsageFlushErrors = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_usage_flush_errors_total", Help: "Failed writes of usage counts (they are kept and retried)."})

	NamespaceLimitRejections = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_namespace_limit_rejections_total", Help: "External starts refused with 429 by a namespace limit, by reason (error code)."}, []string{"ns", "reason"})
	NamespaceLimit = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_namespace_limit", Help: "Configured namespace limits (kind: start_rate, start_burst, open_runs, storage_bytes); absent = no limit."}, []string{"ns", "kind"})
	NamespaceUsage = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_namespace_usage", Help: "Current use measured against namespace limits (kind: open_runs, storage_bytes)."}, []string{"ns", "kind"})
	// Payload cleanup (docs/concepts/payload-cleanup.md).
	PayloadGCObjects = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_payload_gc_objects_total", Help: "Payload objects looked at by the cleanup job, by result: listed, young, referenced, unknown_name, orphan_marked, orphan_confirmed, candidate_referenced, barrier_timeout, deleted, would_delete, kept_referenced, generation_changed, gone, delete_failed."}, []string{"result"})
	PayloadGCDeletedBytes = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_payload_gc_deleted_bytes_total", Help: "Bytes of payload objects deleted by the cleanup job."})
	PayloadGCOrphans = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_payload_gc_orphans", Help: "Payload objects with no reference (kind: all, due = past the grace period), in objects and bytes (unit: objects, bytes)."}, []string{"kind", "unit"})
	PayloadGCLastPass = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_payload_gc_last_pass_timestamp_seconds", Help: "When the payload cleanup job last finished a pass without errors."})
	PayloadGCBackfillDone = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_payload_gc_backfill_done", Help: "1 once every payload reference written before migration 0016 is registered (cleanup may delete only then)."})
	PayloadGCMode = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_payload_gc_mode", Help: "The payload cleanup mode in effect on this replica (1 for the active mode: off, dry-run, on)."}, []string{"mode"})
	PayloadSoftDeleteRetention = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_payload_bucket_soft_delete_retention_seconds", Help: "The payload bucket's soft-delete retention, read at startup (-1 = could not be read)."})
	PayloadSoftDeleteShort = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_payload_bucket_soft_delete_short", Help: "1 if the payload bucket's soft-delete retention is shorter than SUTRA_PITR_WINDOW (or unknown), so objects deleted after a restore point may be gone for good."})
	NamespaceOpenRunsDrift = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_namespace_open_runs_drift", Help: "Counted open runs minus open runs in the runs table, at the last storage measurement (should be 0)."}, []string{"ns"})

	PollersWaiting = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_pollers_waiting", Help: "Worker long polls waiting on this replica."}, []string{"ns", "queue", "kind"})

	// From the database (refreshed every 15s by every replica).
	QueueReady = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_queue_ready_tasks", Help: "Tasks ready and waiting for a worker."}, []string{"ns", "queue", "kind"})
	QueueOldest = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_queue_oldest_ready_seconds", Help: "Age of the oldest ready task (backlog age)."}, []string{"ns", "queue", "kind"})
	QueueRunning = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_queue_running_tasks", Help: "Tasks leased by workers."}, []string{"ns", "queue", "kind"})
	RunsOpen = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_runs_open", Help: "Open runs by status."}, []string{"ns", "status"})
	RunsBlocked = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_runs_blocked", Help: "Runs whose code no longer matches their journal (BLOCKED)."}, []string{"ns"})
	TimerLag = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_timer_lag_seconds", Help: "How late the most overdue unfired timer is."})
	ArchiveLag = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_archive_lag_seconds", Help: "Seconds past retention for the oldest overdue archive."})
	ScheduleLag = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_schedule_lag_seconds", Help: "How late the most overdue schedule fire is."})
)
