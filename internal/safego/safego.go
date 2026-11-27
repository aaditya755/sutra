// Package safego starts goroutines that cannot take the server down.
//
// In Go, recover() only catches a panic in its own goroutine. A panic in a
// goroutine started with a bare `go func()` ends the whole process - every API
// request and every background loop with it - even when the code that started it
// recovers. Every goroutine in the server is therefore started with Go (or runs
// its work through Run), which logs the panic with its stack, counts it
// (sutra_panics_total) and lets the caller treat it as an ordinary failure.
//
// Deferred calls inside fn still run while the panic unwinds, before it is caught
// here, so `defer wg.Done()` and `defer close(done)` inside fn behave as on a
// normal return.
//
// TestNoBareGoStatements (internal/safego) refuses a bare `go` statement anywhere
// else in the server.
package safego

import (
	"fmt"
	"log/slog"
	"runtime/debug"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/testfault"
)

// PanicError is a recovered panic, returned by Run and passed to onPanic.
type PanicError struct {
	Where string
	Value any
	Stack string
}

func (e *PanicError) Error() string { return fmt.Sprintf("panic in %s: %v", e.Where, e.Value) }

// Go runs fn in a new goroutine. A panic in fn is logged and counted, and the
// goroutine ends; the process keeps running.
func Go(where string, fn func()) {
	GoWith(where, fn, nil)
}

// GoWith is Go, and also calls onPanic (in the same goroutine, after fn's own
// deferred calls ran) when fn panicked. A panic inside onPanic is caught too.
func GoWith(where string, fn func(), onPanic func(*PanicError)) {
	go func() { //nolint:safego // the one place a bare go statement is allowed
		if pe := Run(where, fn); pe != nil && onPanic != nil {
			_ = Run(where+" (panic handler)", func() { onPanic(pe) })
		}
	}()
}

// Run calls fn in the current goroutine and returns a panic in it as a
// *PanicError (nil when fn returned normally).
func Run(where string, fn func()) (pe *PanicError) {
	defer func() {
		if r := recover(); r != nil {
			pe = &PanicError{Where: where, Value: r, Stack: string(debug.Stack())}
			metrics.Panics.WithLabelValues(where).Inc()
			slog.Error("panic recovered", "where", where, "panic", fmt.Sprint(r), "stack", pe.Stack)
		}
	}()
	if testfault.PanicAt(where) {
		panic("SUTRA_TEST_PANIC: injected panic")
	}
	fn()
	return nil
}

// Err is Run returning a plain error, for callers that already handle one.
func Err(where string, fn func()) error {
	if pe := Run(where, fn); pe != nil {
		return pe
	}
	return nil
}
