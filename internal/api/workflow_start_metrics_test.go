package api

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/debrajrout/sutra/internal/engine"
	sutraapi "github.com/debrajrout/sutra/sdk/api"
)

func TestWorkflowStartResult(t *testing.T) {
	for _, tc := range []struct {
		name    string
		started bool
		err     error
		want    string
	}{
		{"new run", true, nil, "started"},
		{"existing request", false, nil, "replayed"},
		{"reuse conflict", false, &engine.Error{Code: engine.CodeAlreadyStarted}, "already_started"},
		{"client cancellation", false, fmt.Errorf("database: %w", context.Canceled), "canceled"},
		{"deadline", true, context.DeadlineExceeded, "canceled"},
		{"commit failure", true, errors.New("commit failed"), "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := sutraapi.StartWorkflowResponse{Started: tc.started}
			if got := workflowStartResult(resp, tc.err); got != tc.want {
				t.Fatalf("workflowStartResult() = %q, want %q", got, tc.want)
			}
		})
	}
}
