package engine

import (
	"testing"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestBulkTarget(t *testing.T) {
	id := uuid.NewString()
	if _, err := bulkTarget(nil, nil); err == nil {
		t.Error("neither filter nor run_ids accepted")
	}
	if _, err := bulkTarget(&api.RunFilter{}, []string{id}); err == nil {
		t.Error("both filter and run_ids accepted")
	}
	if _, err := bulkTarget(nil, []string{}); err == nil {
		t.Error("empty run_ids accepted")
	}
	if _, err := bulkTarget(nil, []string{"x"}); err == nil {
		t.Error("bad run id accepted")
	}
	many := make([]string, api.BulkMaxRunIDs+1)
	for i := range many {
		many[i] = uuid.NewString()
	}
	if _, err := bulkTarget(nil, many); err == nil {
		t.Error("too many run_ids accepted")
	}
	ids, err := bulkTarget(nil, []string{id, id})
	if err != nil || len(ids) != 1 {
		t.Errorf("dedupe: %v %v", ids, err)
	}
	if _, err := bulkTarget(&api.RunFilter{Statuses: []string{"TIMED_OUT", "BLOCKED"}}, nil); err != nil {
		t.Errorf("valid filter rejected: %v", err)
	}
	if _, err := bulkTarget(&api.RunFilter{Statuses: []string{"DONE"}}, nil); err == nil {
		t.Error("unknown status accepted")
	}
}

func TestValidateBulkAction(t *testing.T) {
	for _, a := range []string{"cancel", "terminate", "signal"} {
		if validateBulkAction(a) != nil {
			t.Errorf("%s rejected", a)
		}
	}
	if validateBulkAction("delete") == nil {
		t.Error("delete accepted")
	}
}
