// Package config reads server settings from environment variables.
// Every setting and its default is listed in .env.example and docs/reference/settings.md.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	HTTPAddr                string
	DatabaseURL             string
	DBMaxConns              int32
	DBNamespaceLockMaxConns int32
	PayloadMax              int           // max bytes for any single payload
	PayloadInlineMax        int           // payloads up to this size stay in Postgres; bigger ones go to GCS
	GCSBucket               string        // bucket for big payloads ("" = keep everything inline; dev only)
	PollTimeout             time.Duration // how long a long poll waits for a task
	WorkflowTaskLease       time.Duration // how long a worker may hold a workflow task without finishing it
	TimerInterval           time.Duration // how often due timers are checked
	ReaperInterval          time.Duration // how often expired leases are checked
	ShutdownGrace           time.Duration
	SchedulerInterval       time.Duration // how often due schedules are checked
	ArchiveInterval         time.Duration // how often the retention archiver runs
	MetricsInterval         time.Duration // how often database gauges are refreshed
	AuthOff                 bool          // SUTRA_AUTH=off: no API keys (local dev only)
	AuthCacheTTL            time.Duration // how long key lookups are cached
	BootstrapAdminKey       string        // ensures a super-admin key with this value exists
	LogLevel                string

	// History and usage (docs/concepts/event-history.md, docs/concepts/usage.md).
	HistoryOff              bool          // SUTRA_HISTORY=off: write no events
	HistoryMaxAttemptEvents int           // per-attempt events kept per step before thinning to every 100th
	UsageFlushInterval      time.Duration // how often in-memory usage counts are written
	StorageInterval         time.Duration // how often per-namespace storage is measured (0 = never)
	StartupDBWait           time.Duration // how long the server keeps retrying the database at start

	// Namespace limits (docs/concepts/namespace-limits.md).
	LimitsCacheTTL time.Duration // how long each replica caches a namespace's limits

	// Payload cleanup and restore safety (docs/concepts/payload-cleanup.md).
	PayloadGC         string        // SUTRA_PAYLOAD_GC: off (default) | dry-run | on
	PayloadGCGrace    time.Duration // objects must be unreferenced (and older than) this long before they are deleted
	PayloadGCInterval time.Duration // time between cleanup passes
	PayloadGCSlice    time.Duration // most time one pass may take
	PayloadGCPage     int           // objects / rows per step
	PITRWindow        time.Duration // oldest point the database could be restored to: max(PITR window, backup retention)

	// Scale and observability (docs/concepts/sticky-workers.md, docs/concepts/tracing.md,
	// docs/concepts/payloads-and-gcs.md).
	PayloadConcurrency int           // SUTRA_PAYLOAD_CONCURRENCY: GCS uploads/downloads one request runs at once
	PayloadCompression string        // SUTRA_PAYLOAD_COMPRESSION: off (default) | zstd. Reading compressed payloads always works.
	BatchNotify        bool          // Coalesce queue wakeups after commit.
	StickyOn           bool          // SUTRA_STICKY=on: route a run's next task to the worker that cached it
	StickyTimeout      time.Duration // SUTRA_STICKY_TIMEOUT: how long that task waits for that worker
	StageMaxBytes      int64         // SUTRA_STAGE_MAX_BYTES: most payload bytes one workflow-task lease may stage
	TracingOn          bool          // SUTRA_TRACING=on: OpenTelemetry spans to the OTLP collector in OTEL_ settings

	// Background loop supervision (docs/concepts/health-and-supervision.md).
	LoopDownAfter  time.Duration // a loop that keeps crashing this long counts as unhealthy
	LoopFatalAfter time.Duration // unhealthy this long: the process exits (if LoopFatalExit)
	LoopFatalExit  bool          // SUTRA_LOOP_FATAL_EXIT (default true)
}

func Load() (Config, error) {
	c := Config{
		HTTPAddr:    env("SUTRA_HTTP_ADDR", ":7233"),
		DatabaseURL: env("SUTRA_DATABASE_URL", ""),
		LogLevel:    env("SUTRA_LOG_LEVEL", "info"),
	}
	if c.DatabaseURL == "" {
		// No built-in default: a pod with a missing secret must fail, not quietly try localhost.
		return c, fmt.Errorf("SUTRA_DATABASE_URL is required")
	}
	var err error
	if c.DBMaxConns, err = envInt32("SUTRA_DB_MAX_CONNS", 20); err != nil {
		return c, err
	}
	if c.DBNamespaceLockMaxConns, err = envInt32("SUTRA_DB_NAMESPACE_LOCK_MAX_CONNS", 8); err != nil {
		return c, err
	}
	if c.PayloadMax, err = envInt("SUTRA_PAYLOAD_MAX", 10<<20); err != nil {
		return c, err
	}
	if c.PayloadInlineMax, err = envInt("SUTRA_PAYLOAD_INLINE_MAX", 64<<10); err != nil {
		return c, err
	}
	c.GCSBucket = env("SUTRA_GCS_BUCKET", "")
	requireBucket, err := strconv.ParseBool(env("SUTRA_REQUIRE_GCS_BUCKET", "false"))
	if err != nil {
		return c, fmt.Errorf("SUTRA_REQUIRE_GCS_BUCKET: %w", err)
	}
	if requireBucket && c.GCSBucket == "" {
		return c, fmt.Errorf("SUTRA_GCS_BUCKET is required for this deployment")
	}
	switch a := env("SUTRA_AUTH", "on"); a {
	case "on":
	case "off":
		c.AuthOff = true
	default:
		return c, fmt.Errorf("SUTRA_AUTH must be on or off, got %q", a)
	}
	c.BootstrapAdminKey = env("SUTRA_BOOTSTRAP_ADMIN_KEY", "")
	switch h := env("SUTRA_HISTORY", "on"); h {
	case "on":
	case "off":
		c.HistoryOff = true
	default:
		return c, fmt.Errorf("SUTRA_HISTORY must be on or off, got %q", h)
	}
	if c.HistoryMaxAttemptEvents, err = envInt("SUTRA_HISTORY_MAX_ATTEMPT_EVENTS", 50); err != nil {
		return c, err
	}
	switch c.PayloadGC = env("SUTRA_PAYLOAD_GC", "off"); c.PayloadGC {
	case "off", "dry-run", "on":
	default:
		return c, fmt.Errorf("SUTRA_PAYLOAD_GC must be off, dry-run or on, got %q", c.PayloadGC)
	}
	// Off by default: every replica must run a version that reads compressed payloads
	// before any replica writes them (docs/concepts/payloads-and-gcs.md#compression).
	switch c.PayloadCompression = env("SUTRA_PAYLOAD_COMPRESSION", "off"); c.PayloadCompression {
	case "off", "zstd":
	default:
		return c, fmt.Errorf("SUTRA_PAYLOAD_COMPRESSION must be off or zstd, got %q", c.PayloadCompression)
	}
	if c.PayloadGCPage, err = envInt("SUTRA_PAYLOAD_GC_PAGE", 500); err != nil {
		return c, err
	}
	if c.PayloadGCPage < 1 || c.PayloadGCPage > 10000 {
		return c, fmt.Errorf("SUTRA_PAYLOAD_GC_PAGE must be between 1 and 10000")
	}
	stageMax, err := envInt("SUTRA_STAGE_MAX_BYTES", 1<<30)
	if err != nil {
		return c, err
	}
	if stageMax < 0 {
		return c, fmt.Errorf("SUTRA_STAGE_MAX_BYTES must be >= 0 (0 = no cap)")
	}
	c.StageMaxBytes = int64(stageMax)
	if c.PayloadConcurrency, err = envInt("SUTRA_PAYLOAD_CONCURRENCY", 16); err != nil {
		return c, err
	}
	if c.PayloadConcurrency < 1 || c.PayloadConcurrency > 256 {
		return c, fmt.Errorf("SUTRA_PAYLOAD_CONCURRENCY must be between 1 and 256")
	}
	if c.BatchNotify, err = onOff("SUTRA_BATCH_NOTIFY", "off"); err != nil {
		return c, err
	}
	if c.StickyOn, err = onOff("SUTRA_STICKY", "off"); err != nil {
		return c, err
	}
	if c.TracingOn, err = onOff("SUTRA_TRACING", "off"); err != nil {
		return c, err
	}
	if c.LoopFatalExit, err = strconv.ParseBool(env("SUTRA_LOOP_FATAL_EXIT", "true")); err != nil {
		return c, fmt.Errorf("SUTRA_LOOP_FATAL_EXIT: %w", err)
	}
	if c.HistoryMaxAttemptEvents < 0 {
		return c, fmt.Errorf("SUTRA_HISTORY_MAX_ATTEMPT_EVENTS must be >= 0")
	}
	for _, d := range []struct {
		key  string
		def  time.Duration
		dest *time.Duration
	}{
		{"SUTRA_POLL_TIMEOUT", 60 * time.Second, &c.PollTimeout},
		{"SUTRA_WORKFLOW_TASK_LEASE", 30 * time.Second, &c.WorkflowTaskLease},
		{"SUTRA_TIMER_INTERVAL", 500 * time.Millisecond, &c.TimerInterval},
		{"SUTRA_REAPER_INTERVAL", time.Second, &c.ReaperInterval},
		{"SUTRA_SHUTDOWN_GRACE", 30 * time.Second, &c.ShutdownGrace},
		{"SUTRA_SCHEDULER_INTERVAL", time.Second, &c.SchedulerInterval},
		{"SUTRA_ARCHIVE_INTERVAL", 10 * time.Minute, &c.ArchiveInterval},
		{"SUTRA_METRICS_INTERVAL", 15 * time.Second, &c.MetricsInterval},
		{"SUTRA_AUTH_CACHE_TTL", 30 * time.Second, &c.AuthCacheTTL},
		{"SUTRA_USAGE_FLUSH_INTERVAL", 10 * time.Second, &c.UsageFlushInterval},
		{"SUTRA_STORAGE_INTERVAL", time.Hour, &c.StorageInterval},
		{"SUTRA_STARTUP_DB_WAIT", 2 * time.Minute, &c.StartupDBWait},
		{"SUTRA_LOOP_DOWN_AFTER", 5 * time.Minute, &c.LoopDownAfter},
		{"SUTRA_LIMITS_CACHE_TTL", 2 * time.Second, &c.LimitsCacheTTL},
		{"SUTRA_LOOP_FATAL_AFTER", 5 * time.Minute, &c.LoopFatalAfter},
		{"SUTRA_PAYLOAD_GC_GRACE", 9 * 24 * time.Hour, &c.PayloadGCGrace},
		{"SUTRA_PAYLOAD_GC_INTERVAL", time.Hour, &c.PayloadGCInterval},
		{"SUTRA_PAYLOAD_GC_SLICE", 5 * time.Minute, &c.PayloadGCSlice},
		{"SUTRA_PITR_WINDOW", 7 * 24 * time.Hour, &c.PITRWindow},
		{"SUTRA_STICKY_TIMEOUT", 5 * time.Second, &c.StickyTimeout},
	} {
		if *d.dest, err = envDuration(d.key, d.def); err != nil {
			return c, err
		}
	}
	if c.PayloadGCInterval <= 0 || c.PayloadGCSlice <= 0 || c.PayloadGCGrace < 0 || c.PITRWindow < 0 {
		return c, fmt.Errorf("SUTRA_PAYLOAD_GC_INTERVAL and SUTRA_PAYLOAD_GC_SLICE must be positive; SUTRA_PAYLOAD_GC_GRACE and SUTRA_PITR_WINDOW must not be negative")
	}
	if c.StickyTimeout < 100*time.Millisecond || c.StickyTimeout > time.Minute {
		return c, fmt.Errorf("SUTRA_STICKY_TIMEOUT must be between 100ms and 1m")
	}
	return c, nil
}

func onOff(k, def string) (bool, error) {
	switch v := env(k, def); v {
	case "on":
		return true, nil
	case "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be on or off, got %q", k, v)
	}
}

func env(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) (int, error) {
	v := env(k, "")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", k, err)
	}
	return n, nil
}

func envInt32(k string, def int32) (int32, error) {
	v := env(k, "")
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 32)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive 32-bit integer", k)
	}
	return int32(n), nil
}

func envDuration(k string, def time.Duration) (time.Duration, error) {
	v := env(k, "")
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", k, err)
	}
	return d, nil
}
