package engine

import (
	"math"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

// Retry defaults, used when a policy leaves a field empty.
const (
	DefaultInitialInterval = time.Second
	DefaultBackoff         = 2.0
	DefaultMaxIntervalMult = 100 // max interval = 100 x initial interval
)

// NextRetry decides whether a failed activity attempt should run again, and after how long.
//
//	attempt         the attempt that just failed (1 = first)
//	scheduledAt     when the activity was first scheduled (for schedule-to-close)
//	now             current time
func NextRetry(opts api.ActivityOptions, attempt int, failure *api.Error, scheduledAt, now time.Time) (time.Duration, bool) {
	p := api.RetryPolicy{}
	if opts.RetryPolicy != nil {
		p = *opts.RetryPolicy
	}
	if failure != nil {
		if failure.NonRetryable {
			return 0, false
		}
		for _, t := range p.NonRetryableTypes {
			if t == failure.Type {
				return 0, false
			}
		}
	}
	if p.MaxAttempts > 0 && attempt >= p.MaxAttempts {
		return 0, false
	}
	delay := Backoff(p, attempt)
	if stc := opts.ScheduleToClose.D(); stc > 0 && now.Add(delay).After(scheduledAt.Add(stc)) {
		return 0, false
	}
	return delay, true
}

// Backoff returns the wait before the attempt after `attempt`:
// initial * coefficient^(attempt-1), capped at the max interval.
func Backoff(p api.RetryPolicy, attempt int) time.Duration {
	initial := p.InitialInterval.D()
	if initial <= 0 {
		initial = DefaultInitialInterval
	}
	coef := p.BackoffCoefficient
	if coef < 1 {
		coef = DefaultBackoff
	}
	maxI := p.MaxInterval.D()
	if maxI <= 0 {
		maxI = initial * DefaultMaxIntervalMult
	}
	if attempt < 1 {
		attempt = 1
	}
	d := float64(initial) * math.Pow(coef, float64(attempt-1))
	if d > float64(maxI) || math.IsInf(d, 0) {
		return maxI
	}
	return time.Duration(d)
}

// WorkflowTaskBackoff is the wait before re-running a workflow task that failed
// (e.g. the workflow code panicked): 1s, 2s, 4s ... up to 1 minute.
func WorkflowTaskBackoff(attempt int) time.Duration {
	return Backoff(api.RetryPolicy{InitialInterval: api.Duration(time.Second), MaxInterval: api.Duration(time.Minute)}, attempt)
}
