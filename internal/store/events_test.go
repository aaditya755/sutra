package store

import (
	"strings"
	"testing"
	"time"
)

func TestRecordAttempt(t *testing.T) {
	o := HistoryOptions{MaxAttemptEvents: 5}
	var got []int
	for a := 1; a <= 300; a++ {
		if o.RecordAttempt(a) {
			got = append(got, a)
		}
	}
	want := []int{1, 2, 3, 4, 5, 100, 200, 300}
	if len(got) != len(want) {
		t.Fatalf("recorded %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("recorded %v, want %v", got, want)
		}
	}
	if !(HistoryOptions{}).RecordAttempt(123456) {
		t.Fatal("0 must mean record every attempt")
	}
}

func TestTrimStringKeepsRunes(t *testing.T) {
	s := strings.Repeat("é", 3000) // 2 bytes each
	out := trimString(s, 2049)
	if !strings.HasPrefix(out, strings.Repeat("é", 1024)+"…") || strings.Contains(out, "�") {
		t.Fatalf("bad trim: %q", out[:20])
	}
	if trimString("short", 10) != "short" {
		t.Fatal("short strings must not change")
	}
}

func TestUsageCounterMergeTakeRestore(t *testing.T) {
	u := NewUsageCounter()
	day := time.Date(2026, 11, 26, 23, 59, 0, 0, time.UTC)
	u.now = func() time.Time { return day }
	u.merge(usageDelta{{"a", "signals"}: 2, {"", "x"}: 5, {"a", ""}: 7})
	u.Add("a", "signals", 3)
	u.Add("b", "timers", 1)
	if u.Pending() != 6 {
		t.Fatalf("pending %d, want 6 (empty ns/metric dropped)", u.Pending())
	}
	m := u.take()
	if m[usageKey{"a", "2026-11-26", "signals"}] != 5 || u.Pending() != 0 {
		t.Fatalf("take: %v", m)
	}
	// A failed flush puts the counts back; new counts on the next day stay separate.
	u.now = func() time.Time { return day.Add(2 * time.Minute) }
	u.Add("a", "signals", 1)
	u.restore(m)
	m = u.take()
	if m[usageKey{"a", "2026-11-26", "signals"}] != 5 || m[usageKey{"a", "2026-11-27", "signals"}] != 1 {
		t.Fatalf("restore/day split: %v", m)
	}
}
