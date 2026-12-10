package store

import (
	"context"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

// TestSearchSpeedOnBigTable checks that common searches stay fast on a big runs table.
// It needs a database with many runs in namespace "big" (see docs/testing/results/2026-11-27-search-bulk.md
// for the seed script), e.g.:
//
//	SUTRA_SEARCH_DB="host=localhost port=5433 user=sutra password=sutra dbname=sutra_explain sslmode=disable" \
//	  go test ./internal/store -run SearchSpeed -v
func TestSearchSpeedOnBigTable(t *testing.T) {
	url := os.Getenv("SUTRA_SEARCH_DB")
	if url == "" {
		t.Skip("SUTRA_SEARCH_DB not set")
	}
	ctx := context.Background()
	db, err := Open(ctx, url, 4, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ago := func(d time.Duration) *time.Time { t := time.Now().Add(-d); return &t }
	yes := true
	cases := []struct {
		name  string
		f     api.RunFilter
		order string
	}{
		{"newest", api.RunFilter{}, ""},
		{"oldest", api.RunFilter{}, api.OrderCreatedAsc},
		{"recently closed", api.RunFilter{}, api.OrderClosedDesc},
		{"status=FAILED", api.RunFilter{Statuses: []string{"FAILED"}}, ""},
		{"status=RUNNING,QUEUED", api.RunFilter{Statuses: []string{"RUNNING", "QUEUED"}}, ""},
		{"status=CANCELED,TIMED_OUT (none)", api.RunFilter{Statuses: []string{"CANCELED", "TIMED_OUT"}}, ""},
		{"status=BLOCKED", api.RunFilter{Statuses: []string{"BLOCKED"}}, ""},
		{"type=Type3", api.RunFilter{Types: []string{"Type3"}}, ""},
		{"type=Type3,Type4", api.RunFilter{Types: []string{"Type3", "Type4"}}, ""},
		{"type=Type3 status=FAILED (none)", api.RunFilter{Types: []string{"Type3"}, Statuses: []string{"FAILED"}}, ""},
		{"type=Type9 status=FAILED", api.RunFilter{Types: []string{"Type9"}, Statuses: []string{"FAILED"}}, ""},
		{"queue=queue-3 oldest", api.RunFilter{Queue: "queue-3"}, api.OrderCreatedAsc},
		{"id_prefix=order-77-", api.RunFilter{IDPrefix: "order-77-"}, ""},
		{"tag org=org7", api.RunFilter{Tags: map[string]string{"org": "org7"}}, ""},
		{"created in one day", api.RunFilter{CreatedAfter: ago(20 * 24 * time.Hour), CreatedBefore: ago(19 * 24 * time.Hour)}, ""},
		{"closed in one hour", api.RunFilter{ClosedAfter: ago(5 * time.Hour), ClosedBefore: ago(4 * time.Hour)}, api.OrderClosedDesc},
		{"schedule_id", api.RunFilter{ScheduleID: "sched-3"}, ""},
		{"concurrency_key", api.RunFilter{ConcurrencyKey: "ck-11"}, ""},
		{"has_task_error", api.RunFilter{HasTaskError: &yes}, ""},
	}
	for _, c := range cases {
		var times []time.Duration
		var cursor *Cursor
		for i := 0; i < 9; i++ { // pgx switches to a generic plan after a few runs: measure both
			t0 := time.Now()
			_, next, err := db.SearchRuns(ctx, "big", &c.f, c.order, cursor, 100)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			times = append(times, time.Since(t0))
			cursor = next
		}
		t0 := time.Now()
		n, capped, err := db.CountRuns(ctx, "big", &c.f, c.order, api.SearchCountCap)
		if err != nil {
			t.Fatal(err)
		}
		countTook := time.Since(t0)
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		t.Logf("%-36s page p50 %6.1fms max %6.1fms | count %6d%s in %6.1fms", c.name,
			ms(times[len(times)/2]), ms(times[len(times)-1]), n, map[bool]string{true: "+", false: " "}[capped], ms(countTook))
		if times[len(times)/2] > 100*time.Millisecond {
			t.Errorf("%s: page p50 %v is too slow", c.name, times[len(times)/2])
		}
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
