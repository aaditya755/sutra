// Package testfault injects failures for the Docker tests of the supervisor and
// safego. Nothing here does anything unless SUTRA_TEST_FAULTS=on, which only the
// e2e compose file sets; production configuration never does.
//
//	SUTRA_TEST_FAULT=<loop>:<panic|exit|stuck|hang|panic-once|exit-once>[,<loop>:<kind>...]
//	    make a supervised background loop fail in that way (stuck: never beats but
//	    stops on shutdown; hang: never beats and ignores shutdown too)
//	SUTRA_TEST_PANIC=<where>   make safego.Run(<where>, ...) panic
//	SUTRA_TEST_STALL_AFTER=5s  shrink the stall limit of the loops named in SUTRA_TEST_FAULT
package testfault

import (
	"os"
	"strings"
	"sync"
	"time"
)

var (
	enabled = os.Getenv("SUTRA_TEST_FAULTS") == "on"
	faults  = parse(os.Getenv("SUTRA_TEST_FAULT"))
	panicAt = strings.TrimSpace(os.Getenv("SUTRA_TEST_PANIC"))

	mu    sync.Mutex
	fired = map[string]bool{}
)

func parse(s string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		if loop, kind, ok := strings.Cut(strings.TrimSpace(part), ":"); ok {
			out[loop] = kind
		}
	}
	return out
}

// Enabled reports whether fault injection is on.
func Enabled() bool { return enabled }

// LoopFault returns the fault to inject into a supervised loop this time ("" = none).
// The "-once" kinds fire on the first run only.
func LoopFault(loop string) string {
	if !enabled {
		return ""
	}
	kind := faults[loop]
	if base, ok := strings.CutSuffix(kind, "-once"); ok {
		mu.Lock()
		defer mu.Unlock()
		if fired[loop] {
			return ""
		}
		fired[loop] = true
		return base
	}
	return kind
}

// LoopHasFault reports whether SUTRA_TEST_FAULT names this loop (the short test stall
// limit applies only to such loops).
func LoopHasFault(loop string) bool { _, ok := faults[loop]; return enabled && ok }

// PanicAt reports whether safego.Run(where) should panic.
func PanicAt(where string) bool { return enabled && panicAt != "" && panicAt == where }

// StallAfter returns the test override for loop stall limits (0 = none).
func StallAfter() time.Duration {
	if !enabled {
		return 0
	}
	d, _ := time.ParseDuration(os.Getenv("SUTRA_TEST_STALL_AFTER"))
	return d
}
