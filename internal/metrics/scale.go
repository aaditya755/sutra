package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Payload uploads, staged payloads, sticky workers and tracing
// (docs/reference/metrics.md#scale-and-observability).
var (
	PayloadUploads = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_payload_uploads_total",
		Help: "Payload objects uploaded to GCS, by result (ok, error, canceled: stopped because another upload of the same batch failed)."},
		[]string{"result"})
	PayloadUploadDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name: "sutra_payload_upload_duration_seconds", Help: "Time to upload one payload object to GCS.",
		Buckets: []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10}})
	PayloadDownloads = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_payload_downloads_total", Help: "Payload objects read from GCS, by result (ok, error)."}, []string{"result"})
	PayloadsStaged = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_payloads_staged_total",
		Help: "Payloads sent to the staging endpoint before a workflow task completes, by result (uploaded, inline, error)."},
		[]string{"result"})
	PayloadsStagedBytes = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_payloads_staged_bytes_total", Help: "Bytes uploaded through the staging endpoint."})
	StagedRefsUsed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_staged_refs_total",
		Help: "Staged payload references in workflow task completions, by result (accepted, rejected)."}, []string{"result"})

	StickyTasks = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "sutra_sticky_tasks_total",
		Help: "Workflow tasks of runs a worker had cached, by result: hit (the caching worker took it and got only what is new), " +
			"fallback (another worker took it after the sticky timeout), full (the caching worker asked for the full journal: its cache had lost the run)."},
		[]string{"result"})
	StickyEnabled = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_sticky_enabled", Help: "1 when sticky workers are on (SUTRA_STICKY=on)."})

	TracingEnabled = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "sutra_tracing_enabled", Help: "1 when OpenTelemetry tracing is on (SUTRA_TRACING=on)."})
	TracingSpansExported = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_tracing_spans_exported_total", Help: "Spans sent to the OTLP collector."})
	TracingExportErrors = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_tracing_export_errors_total", Help: "Failed span exports (each failed batch counts once) and other OpenTelemetry errors."})
	TracingSpansDropped = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sutra_tracing_spans_dropped_total", Help: "Spans lost because their export batch failed."})

	// Autovacuum health of the hot tables (migration 0019), from pg_stat_user_tables.
	// Same value on every replica: use max().
	TableTuples = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_table_tuples", Help: "Live and dead rows of the hot tables (pg_stat_user_tables), by table and state (live, dead)."},
		[]string{"table", "state"})
	TableSinceVacuum = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "sutra_table_seconds_since_vacuum", Help: "Seconds since the table was last vacuumed (auto or manual); -1 = not since the statistics reset."},
		[]string{"table"})
)
