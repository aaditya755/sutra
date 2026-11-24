package engine

import (
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestCronNext(t *testing.T) {
	c, err := compileSpec(api.ScheduleSpec{Cron: "30 9 * * *", Timezone: "Asia/Kolkata"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC) // 05:30 IST
	n, ok := c.next(from)
	if !ok || !n.Equal(time.Date(2026, 11, 17, 4, 0, 0, 0, time.UTC)) { // 09:30 IST
		t.Fatalf("got %v", n)
	}
}

func TestIntervalNext(t *testing.T) {
	anchor := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c, _ := compileSpec(api.ScheduleSpec{Interval: api.Duration(15 * time.Minute), StartAt: &anchor}, time.Now())
	n, _ := c.next(anchor.Add(16 * time.Minute))
	if !n.Equal(anchor.Add(30 * time.Minute)) {
		t.Fatalf("got %v", n)
	}
	n, _ = c.next(anchor.Add(-time.Hour))
	if !n.Equal(anchor) {
		t.Fatalf("before start: got %v", n)
	}
	end := anchor.Add(time.Hour)
	c, _ = compileSpec(api.ScheduleSpec{Interval: api.Duration(15 * time.Minute), StartAt: &anchor, EndAt: &end}, time.Now())
	if _, ok := c.next(end); ok {
		t.Fatal("past end should have no next")
	}
}

func TestSpecErrors(t *testing.T) {
	bad := []api.ScheduleSpec{{}, {Cron: "nope"}, {Cron: "* * * * *", Interval: api.Duration(time.Minute)}, {Interval: api.Duration(time.Millisecond)}, {Cron: "@daily", Timezone: "Mars/Base"}}
	for i, s := range bad {
		if _, err := compileSpec(s, time.Now()); err == nil {
			t.Errorf("case %d should fail", i)
		}
	}
}

func TestJitterStable(t *testing.T) {
	c, _ := compileSpec(api.ScheduleSpec{Cron: "@hourly", Jitter: api.Duration(time.Minute)}, time.Now())
	n := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	a, b := c.jitterFor("s1", n), c.jitterFor("s1", n)
	if a != b || a < 0 || a >= time.Minute {
		t.Fatalf("jitter %v %v", a, b)
	}
}

func TestJitterKeepsFiresInOrder(t *testing.T) {
	anchor := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c, err := compileSpec(api.ScheduleSpec{Interval: api.Duration(time.Second), Jitter: api.Duration(time.Hour)}, anchor)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 100 {
		nominal := anchor.Add(time.Duration(i) * time.Second)
		if delay := c.jitterFor("billing", nominal); delay >= time.Second {
			t.Fatalf("fire crosses next occurrence: %v", delay)
		}
	}
}
