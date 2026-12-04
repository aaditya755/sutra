package main

import (
	"context"
	"time"
)

// Input is the one input type every comparison workflow takes, on both engines.
type Input struct {
	InitialMS     int    `json:"initial_ms,omitempty"`
	MaxMS         int    `json:"max_ms,omitempty"`
	MaxAttempts   int    `json:"max_attempts,omitempty"` // 0 = unlimited
	ActivityQueue string `json:"activity_queue,omitempty"`
	Seconds       int    `json:"seconds,omitempty"`
	HBTimeoutMS   int    `json:"hb_timeout_ms,omitempty"`
	TimerMS       int    `json:"timer_ms,omitempty"`
	ChildID       string `json:"child_id,omitempty"`
	ChildSleepMS  int    `json:"child_sleep_ms,omitempty"`
	// h, i, j
	Count             int `json:"count,omitempty"`
	SleepMS           int `json:"sleep_ms,omitempty"`
	ChildRunTimeoutMS int `json:"child_run_timeout_ms,omitempty"`
}

// Pending is one pending activity, normalized so both engines can be compared.
type Pending struct {
	Name             string
	RawState         string // the engine's own word
	State            string // SCHEDULED | STARTED | RETRY_WAIT | CANCEL_REQUESTED
	Attempt          int
	MaxAttempts      int // 0 = unlimited
	FailType         string
	FailMsg          string
	LastWorker       string
	NextAttemptAt    *time.Time
	RetryInterval    *time.Duration
	LastStartedAt    *time.Time
	LastFailedAt     *time.Time
	LastHeartbeatAt  *time.Time
	HeartbeatDetails string // JSON text
	HeartbeatTimeout *time.Duration
	ScheduledAt      *time.Time
}

// Ev is one history event: the engine's own type, the canonical (Sutra-named) type it
// maps to ("" = no counterpart, see the mapping table), and the fields we compare.
type Ev struct {
	Raw       string
	Canon     string
	DropWhy   string // why it has no counterpart (expected difference id)
	At        time.Time
	Attempt   int
	Worker    string
	ErrType   string
	ErrMsg    string
	StartedAt *time.Time
	Extra     map[string]any
}

// Closed is how a run ended.
type Closed struct {
	Status  string // COMPLETED | FAILED | CANCELED | TERMINATED
	ErrType string // root cause type
	ErrMsg  string // root cause message
	Wrapped string // outer error, if the engine wraps the cause
}

// Engine is what a scenario needs from Temporal or Sutra.
type Engine interface {
	Name() string
	// StartWorker runs workflows and activities on queue, in this process.
	StartWorker(queue, identity string) (stop func(), err error)
	// StartActivityWorker runs only activities on queue, in this process.
	StartActivityWorker(queue, identity string) (stop func(), err error)
	Start(ctx context.Context, id, queue, wfType string, in Input) (runID string, err error)
	Signal(ctx context.Context, id, runID, name string, v any) error
	Cancel(ctx context.Context, id, runID string) error
	Terminate(ctx context.Context, id, runID, reason string) error
	Wait(ctx context.Context, id, runID string) (Closed, error)
	Pending(ctx context.Context, id, runID string) ([]Pending, error)
	Events(ctx context.Context, id, runID string) ([]Ev, error)
	// ChildRunID finds the run id of a child started by the given parent run.
	ChildRunID(ctx context.Context, parentID, parentRunID string) (childID, childRunID string, err error)
}
