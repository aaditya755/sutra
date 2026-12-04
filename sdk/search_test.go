package sutra

import (
	"testing"
	"time"
)

func TestListOptionsQuery(t *testing.T) {
	yes := true
	o := ListOptions{Status: "RUNNING", WorkflowType: "A", Tags: map[string]string{"sutra.backfill": "b"}, Limit: 10,
		SearchOptions: SearchOptions{Statuses: []string{"BLOCKED"}, Types: []string{"B"}, Queue: "q", IDPrefix: "p",
			CreatedAfter: time.Date(2026, 11, 27, 1, 2, 3, 0, time.FixedZone("x", 3600)), HasTaskError: &yes,
			Order: "created_asc", Cursor: "c", Count: true}}
	q := o.query()
	for k, want := range map[string]string{"status": "RUNNING,BLOCKED", "type": "A,B", "queue": "q", "id_prefix": "p",
		"created_after": "2026-11-27T00:02:03Z", "has_task_error": "true", "order": "created_asc", "cursor": "c",
		"count": "true", "limit": "10", "tag.sutra.backfill": "b"} {
		if got := q.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if q.Has("closed_before") || q.Has("run_id") {
		t.Errorf("empty fields sent: %v", q)
	}
}
