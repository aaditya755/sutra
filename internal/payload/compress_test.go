package payload

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
)

// fakeGCS is an in-memory bucket for the upload/download hooks.
type fakeGCS struct {
	mu      sync.Mutex
	objects map[string][]byte
	failAt  int // fail the n-th upload (1-based); 0 = never
	uploads int
}

func (f *fakeGCS) store(inline int, compress bool) *Store {
	f.objects = map[string][]byte{}
	return &Store{InlineMax: inline, Max: 4 << 20, Bucket: "test", Compress: compress,
		upload: func(ctx context.Context, name string, data []byte) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.uploads++
			if f.failAt > 0 && f.uploads == f.failAt {
				return errors.New("injected upload failure")
			}
			f.objects[name] = append([]byte{}, data...)
			return nil
		},
		download: func(ctx context.Context, name string) ([]byte, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			b, ok := f.objects[name]
			if !ok {
				return nil, fmt.Errorf("no object %s", name)
			}
			return b, nil
		},
	}
}

func jsonOf(n int) []byte {
	rows := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		rows = append(rows, map[string]any{"id": i, "sku": fmt.Sprintf("SKU-%05d", i*7919%20000), "status": "PAID"})
	}
	b, _ := json.Marshal(rows)
	return b
}

// With compression off nothing changes: the bytes stored are the bytes given, inline
// and in GCS (rolling deploys rely on this until every replica can read zstd).
func TestCompressionOffStoresRaw(t *testing.T) {
	ctx := context.Background()
	f := &fakeGCS{}
	s := f.store(4<<10, false)
	small, big := jsonOf(20), jsonOf(2000)
	got, err := s.Put(ctx, "ns", small)
	if err != nil || !bytes.Equal(got, small) {
		t.Fatalf("inline: %v, stored form changed", err)
	}
	ref, err := s.Put(ctx, "ns", big)
	if err != nil || !IsRef(ref) {
		t.Fatalf("big: %v %q", err, ref)
	}
	name, _ := RefObject(ref)
	if !bytes.Equal(f.objects[name], big) {
		t.Fatal("object body is not the raw payload")
	}
}

func TestCompressionOnRoundTrips(t *testing.T) {
	ctx := context.Background()
	f := &fakeGCS{}
	s := f.store(4<<10, true)
	tiny, small, big := []byte(`{"a":1}`), jsonOf(20), jsonOf(2000)

	storedTiny, _ := s.Put(ctx, "ns", tiny)
	storedSmall, _ := s.Put(ctx, "ns", small)
	ref, err := s.Put(ctx, "ns", big)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedTiny, tiny) {
		t.Fatal("a payload under CompressMin must stay raw")
	}
	if !IsCompressed(storedSmall) || len(storedSmall) >= len(small) {
		t.Fatalf("inline payload not compressed: %d -> %d bytes", len(small), len(storedSmall))
	}
	name, ok := RefObject(ref)
	if !ok || !IsCompressed(f.objects[name]) {
		t.Fatal("big payload: want a reference to a compressed object")
	}
	// Placement is decided on the raw size, as before: big still goes to GCS even
	// though its compressed form would fit inline.
	if len(f.objects[name]) > s.InlineMax {
		t.Logf("note: compressed object is %d bytes", len(f.objects[name]))
	}
	for _, tc := range []struct {
		stored, want []byte
	}{{storedTiny, tiny}, {storedSmall, small}, {ref, big}} {
		got, err := s.Get(ctx, tc.stored)
		if err != nil || !bytes.Equal(got, tc.want) {
			t.Fatalf("Get: %v (got %d bytes, want %d)", err, len(got), len(tc.want))
		}
	}
	if RawSize(storedSmall) != len(small) {
		t.Fatalf("RawSize %d, want %d", RawSize(storedSmall), len(small))
	}
}

// After turning compression off (rollback), every compressed value written while it
// was on is still read correctly, inline and in GCS. Old raw objects keep working
// with compression on.
func TestReadsDoNotDependOnTheSetting(t *testing.T) {
	ctx := context.Background()
	f := &fakeGCS{}
	on := f.store(4<<10, true)
	small, big := jsonOf(20), jsonOf(2000)
	cSmall, _ := on.Put(ctx, "ns", small)
	cRef, _ := on.Put(ctx, "ns", big)

	off := *on
	off.Compress = false
	rawRef, _ := off.Put(ctx, "ns", big)

	for _, s := range []*Store{on, &off} {
		items := [][]byte{cSmall, cRef, rawRef, small, nil}
		want := [][]byte{small, big, big, small, nil}
		ptrs := make([]*[]byte, len(items))
		for i := range items {
			ptrs[i] = &items[i]
		}
		if err := s.GetAll(ctx, ptrs, 4); err != nil {
			t.Fatalf("compress=%v: %v", s.Compress, err)
		}
		for i := range items {
			if !bytes.Equal(items[i], want[i]) {
				t.Fatalf("compress=%v item %d: got %d bytes, want %d", s.Compress, i, len(items[i]), len(want[i]))
			}
		}
	}
}

// PutAll stays all or nothing: when an upload fails, no item is changed, so inline
// items are not left half-encoded either.
func TestPutAllFailureChangesNothing(t *testing.T) {
	f := &fakeGCS{failAt: 2}
	s := f.store(4<<10, true)
	small, big1, big2 := jsonOf(20), jsonOf(2000), jsonOf(2100)
	items := [][]byte{append([]byte{}, small...), append([]byte{}, big1...), append([]byte{}, big2...)}
	ptrs := []*[]byte{&items[0], &items[1], &items[2]}
	if err := s.PutAll(context.Background(), "ns", ptrs, 1); err == nil {
		t.Fatal("want the injected failure")
	}
	if !bytes.Equal(items[0], small) || !bytes.Equal(items[1], big1) || !bytes.Equal(items[2], big2) {
		t.Fatal("an item changed although the batch failed")
	}

	f2 := &fakeGCS{}
	s2 := f2.store(4<<10, true)
	if err := s2.PutAll(context.Background(), "ns", ptrs, 2); err != nil {
		t.Fatal(err)
	}
	if !IsCompressed(items[0]) || !IsRef(items[1]) || !IsRef(items[2]) {
		t.Fatal("after success: want inline compressed and two references")
	}
}

// The size limit applies to the payload, not to its compressed form.
func TestLimitIsOnRawSize(t *testing.T) {
	f := &fakeGCS{}
	s := f.store(4<<10, true)
	s.Max = 64 << 10
	big := bytes.Repeat([]byte("a"), 100<<10) // compresses to a few hundred bytes
	if _, err := s.Put(context.Background(), "ns", big); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
	ptrs := []*[]byte{&big}
	if err := s.PutAll(context.Background(), "ns", ptrs, 1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("PutAll: got %v, want ErrTooLarge", err)
	}
}

// A damaged compressed value is an error, never wrong data.
func TestCorruptValueIsAnError(t *testing.T) {
	f := &fakeGCS{}
	s := f.store(4<<10, true)
	stored, _ := s.Put(context.Background(), "ns", jsonOf(50))
	bad := append([]byte{}, stored[:len(stored)-8]...)
	if _, err := s.Get(context.Background(), bad); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("got %v, want ErrCorrupt", err)
	}
}
