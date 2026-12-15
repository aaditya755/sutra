package store

import "github.com/google/uuid"

// NewID returns a new time-ordered UUID (version 7) for a row's primary key:
// run IDs, bulk operation IDs and backfill IDs.
//
// The first 48 bits are the creation time in milliseconds, so new IDs sort after
// older ones. Postgres then adds them at the right edge of every index that starts
// with the ID (runs, steps, run_events, tasks, signals) instead of at random pages:
// indexes stay about 20% smaller and recent runs share a few hot pages in memory.
// The other 74 bits are random, so IDs stay unique across servers and unguessable
// within a millisecond.
//
// Not for random tokens or short suffixes: the leading characters are a timestamp.
func NewID() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		// NewV7 fails only if the system random source fails. A random v4 ID is
		// still correct, just not time-ordered.
		return uuid.New()
	}
	return id
}
