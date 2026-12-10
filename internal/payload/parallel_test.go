package payload

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// hooked returns a store whose uploads go to fn (no GCS).
func hooked(inline int, fn func(ctx context.Context, name string, data []byte) error) *Store {
	return &Store{InlineMax: inline, Max: 1 << 20, Bucket: "test", upload: fn}
}

func TestPutAllBoundedAndReplaces(t *testing.T) {
	var inFlight, peak atomic.Int32
	var mu sync.Mutex
	saved := map[string]string{}
	s := hooked(4, func(ctx context.Context, name string, data []byte) error {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		mu.Lock()
		saved[name] = string(data)
		mu.Unlock()
		return nil
	})
	var items []*[]byte
	for i := range 100 {
		b := []byte(fmt.Sprintf(`"payload-%03d"`, i))
		items = append(items, &b)
	}
	small := []byte(`"ab"`)
	items = append(items, &small, nil)
	if err := s.PutAll(context.Background(), "été", items, 5); err != nil {
		t.Fatal(err)
	}
	if p := peak.Load(); p > 5 || p < 2 {
		t.Fatalf("peak in-flight uploads %d, want 2..5", p)
	}
	for i, it := range items[:100] {
		name, ok := RefObject(*it)
		if !ok || !IsPayloadName(name) || !strings.HasPrefix(name, "payloads/été/") {
			t.Fatalf("item %d: %q", i, *it)
		}
		if saved[name] != fmt.Sprintf(`"payload-%03d"`, i) {
			t.Fatalf("item %d uploaded %q", i, saved[name])
		}
	}
	if string(small) != `"ab"` {
		t.Fatalf("inline payload changed: %q", small)
	}
}

// The first failed upload stops the batch: no new uploads start, the running ones are
// canceled, PutAll returns only after all of them ended, and no item is replaced (so
// the caller saves no reference to any object of the batch).
func TestPutAllFirstErrorStopsBatch(t *testing.T) {
	boom := errors.New("boom")
	var started, running atomic.Int32
	s := hooked(0, func(ctx context.Context, name string, data []byte) error {
		n := started.Add(1)
		running.Add(1)
		defer running.Add(-1)
		if n == 3 {
			return boom
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
			return nil
		}
	})
	var items []*[]byte
	orig := make([]string, 200)
	for i := range 200 {
		b := []byte(fmt.Sprintf(`"x%d"`, i))
		orig[i] = string(b)
		items = append(items, &b)
	}
	err := s.PutAll(context.Background(), "ns", items, 4)
	if !errors.Is(err, boom) {
		t.Fatalf("want boom, got %v", err)
	}
	if r := running.Load(); r != 0 {
		t.Fatalf("%d uploads still running after PutAll returned", r)
	}
	if n := started.Load(); n > 8 {
		t.Fatalf("%d uploads started after the failure; want the batch to stop (<= 8)", n)
	}
	for i, it := range items {
		if string(*it) != orig[i] || IsRef(*it) {
			t.Fatalf("item %d replaced after a failed batch: %q", i, *it)
		}
	}
}

func TestPutAllTooLargeUploadsNothing(t *testing.T) {
	var started atomic.Int32
	s := hooked(0, func(ctx context.Context, name string, data []byte) error { started.Add(1); return nil })
	s.Max = 10
	a, b := []byte(`"ok"`), []byte(`"this one is too long"`)
	if err := s.PutAll(context.Background(), "ns", []*[]byte{&a, &b}, 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
	if started.Load() != 0 {
		t.Fatal("uploaded before checking sizes")
	}
}

func TestGetAllParallelAndFirstError(t *testing.T) {
	objects := map[string]string{}
	var refs []*[]byte
	for i := range 50 {
		name := newName("ns")
		objects[name] = fmt.Sprintf(`"v%d"`, i)
		r := MakeRef(name)
		refs = append(refs, &r)
	}
	inline := []byte(`"inline"`)
	refs = append(refs, &inline)
	var peak, inFlight atomic.Int32
	s := &Store{download: func(ctx context.Context, name string) ([]byte, error) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(time.Millisecond)
		v, ok := objects[name]
		if !ok {
			return nil, errors.New("missing")
		}
		return []byte(v), nil
	}}
	if err := s.GetAll(context.Background(), refs, 8); err != nil {
		t.Fatal(err)
	}
	for i := range 50 {
		if string(*refs[i]) != fmt.Sprintf(`"v%d"`, i) {
			t.Fatalf("item %d: %q", i, *refs[i])
		}
	}
	if peak.Load() > 8 {
		t.Fatalf("peak %d > 8", peak.Load())
	}
	missing := MakeRef(newName("ns"))
	keep := MakeRef(newName("ns"))
	objects[string(keep[len(refPrefix):])] = `"k"`
	if err := s.GetAll(context.Background(), []*[]byte{&keep, &missing}, 2); err == nil {
		t.Fatal("want an error for a missing object")
	}
	if !IsRef(keep) {
		t.Fatal("GetAll replaced an item although the batch failed")
	}
}

func TestStagedRefOK(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 30, 0, 0, time.UTC)
	id := "0b7f5a8e-3c1d-4e2f-9a6b-7c8d9e0f1a2b"
	for _, c := range []struct {
		ns, name string
		ok       bool
	}{
		{"a", "payloads/a/2026-12-10/" + id, true},
		{"a", "payloads/a/2026-12-09/" + id, true},                   // yesterday (just after midnight)
		{"a", "payloads/a/2026-12-08/" + id, false},                  // older: could be a cleanup candidate
		{"a", "payloads/b/2026-12-10/" + id, false},                  // another namespace
		{"a", "payloads/a/b/2026-12-10/" + id, false},                // namespace a/b, not a
		{"a/b", "payloads/a/b/2026-12-10/" + id, true},               // namespace with a slash
		{"été", "payloads/été/2026-12-10/" + id, true},               // non-ASCII namespace
		{"a", "payloads/a/2026-12-10/" + strings.ToUpper(id), false}, // not the canonical form
		{"a", "archive/a/2026-12-10/" + id, false},
		{"a", "payloads/a/2026-12-10/" + id + "/x", false},
		{"a", "", false},
	} {
		if got := StagedRefOK(c.ns, c.name, now); got != c.ok {
			t.Errorf("StagedRefOK(%q, %q) = %v, want %v", c.ns, c.name, got, c.ok)
		}
	}
}

// BenchmarkPutAllLatency: 500 uploads with a GCS-like 15 ms round trip, one at a time
// vs SUTRA_PAYLOAD_CONCURRENCY=16 (the fake GCS in Docker serializes writes, so this
// is where the parallel speed-up is measured).
func BenchmarkPutAllLatency(b *testing.B) {
	for _, conc := range []int{1, 4, 16} {
		b.Run(fmt.Sprintf("conc=%d", conc), func(b *testing.B) {
			s := &Store{InlineMax: 10, Max: 1 << 20, Bucket: "test", upload: func(ctx context.Context, _ string, _ []byte) error {
				time.Sleep(15 * time.Millisecond)
				return nil
			}}
			for i := 0; i < b.N; i++ {
				items := make([]*[]byte, 500)
				for k := range items {
					d := []byte(strings.Repeat("x", 2000))
					items[k] = &d
				}
				if err := s.PutAll(context.Background(), "ns", items, conc); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
