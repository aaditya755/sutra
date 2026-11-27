package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestCursorRoundTrip(t *testing.T) {
	at := time.Date(2026, 11, 27, 10, 0, 0, 123456000, time.UTC)
	c := Cursor{Order: api.OrderCreatedAsc, At: at.UnixMicro(), ID: uuid.New()}
	s := EncodeCursor(c)
	if strings.ContainsAny(s, "+/=") {
		t.Fatalf("cursor is not URL safe: %q", s)
	}
	got, err := DecodeCursor(s, api.OrderCreatedAsc)
	if err != nil || *got != c {
		t.Fatalf("got %+v, %v; want %+v", got, err, c)
	}
	if !got.time().Equal(at) {
		t.Fatalf("time %v, want %v", got.time(), at)
	}
	if c, err := DecodeCursor("", api.OrderCreatedDesc); c != nil || err != nil {
		t.Fatalf("empty cursor: %v %v", c, err)
	}
}

func TestCursorRejects(t *testing.T) {
	good := EncodeCursor(Cursor{Order: api.OrderCreatedDesc, At: 1, ID: uuid.New()})
	for name, s := range map[string]string{
		"other order": good,
		"not base64":  "!!!",
		"not json":    "bm90LWpzb24",
		"no run id":   EncodeCursor(Cursor{Order: api.OrderClosedDesc, At: 1}),
	} {
		if _, err := DecodeCursor(s, api.OrderClosedDesc); err != ErrBadCursor {
			t.Errorf("%s: want ErrBadCursor, got %v", name, err)
		}
	}
}

func TestFilterQuery(t *testing.T) {
	yes := true
	at := time.Now()
	q, err := filterQuery("ns1", &api.RunFilter{
		Statuses: []string{"RUNNING", "FAILED", "BLOCKED"}, Types: []string{"A"}, Queue: "q", IDPrefix: "ord-",
		Tags: map[string]string{"sutra.backfill": "x"}, CreatedAfter: &at, ClosedBefore: &at, HasTaskError: &yes,
		ParentRunID: uuid.NewString(), ScheduleID: "s", ConcurrencyKey: "k",
	})
	if err != nil {
		t.Fatal(err)
	}
	sql := q.sql()
	for _, want := range []string{"ns = $1", "status = ANY($2)", "task_error->>'type' = 'NonDeterminism'", "workflow_type = $3",
		"queue = $4", "workflow_id ~>=~ $5 AND workflow_id ~<~ $6 AND starts_with(workflow_id, $7)", "tags @> $8::jsonb",
		"created_at >= $9", "closed_at < $10", "schedule_id = $11", "parent_run_id = $12", "concurrency_key = $13",
		"task_error IS NOT NULL"} {
		if !strings.Contains(sql, want) {
			t.Errorf("missing %q in %s", want, sql)
		}
	}
	if len(q.args) != 13 {
		t.Errorf("args = %d, want 13", len(q.args))
	}
	if q.args[5] != "ord." {
		t.Errorf("prefix upper bound = %q", q.args[5])
	}
	if _, err := filterQuery("ns", &api.RunFilter{RunID: "nope"}); err == nil {
		t.Error("bad run_id accepted")
	}
}

func TestOpenFilter(t *testing.T) {
	if g := openFilter(nil); len(g.Statuses) != 2 {
		t.Errorf("nil filter -> %v", g.Statuses)
	}
	g := openFilter(&api.RunFilter{Statuses: []string{"FAILED", "BLOCKED", "QUEUED"}})
	if strings.Join(g.Statuses, ",") != "BLOCKED,QUEUED" {
		t.Errorf("got %v", g.Statuses)
	}
	if g := openFilter(&api.RunFilter{Statuses: []string{"COMPLETED"}}); g.Statuses[0] != "-none-" {
		t.Errorf("closed-only filter must match nothing, got %v", g.Statuses)
	}
}

func TestPrefixUpper(t *testing.T) {
	for in, want := range map[string]string{"ord-": "ord.", "a": "b", "abc~": "abc\x7f", "zé": "zé\U0010FFFF"} {
		if got := prefixUpper(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestBranches(t *testing.T) {
	if n := len(branches(&api.RunFilter{Statuses: []string{"FAILED", "TERMINATED"}, Types: []string{"A", "B", "A"}})); n != 4 {
		t.Errorf("2 statuses x 2 types: %d branches", n)
	}
	if n := len(branches(&api.RunFilter{Statuses: []string{"FAILED"}})); n != 1 {
		t.Errorf("one status: %d branches", n)
	}
	// BLOCKED runs are also RUNNING: splitting would return them twice.
	if b := branches(&api.RunFilter{Statuses: []string{"RUNNING", "BLOCKED"}}); len(b) != 1 || len(b[0].Statuses) != 2 {
		t.Errorf("RUNNING+BLOCKED must not be split: %+v", b)
	}
	if n := len(branches(&api.RunFilter{Statuses: []string{"FAILED", "BLOCKED"}})); n != 2 {
		t.Errorf("FAILED+BLOCKED: %d branches", n)
	}
	many := make([]string, 40)
	for i := range many {
		many[i] = fmt.Sprint("T", i)
	}
	if n := len(branches(&api.RunFilter{Types: many})); n != 1 {
		t.Errorf("too many values must not be split: %d", n)
	}
}
