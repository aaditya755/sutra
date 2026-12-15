//go:build !race

package payload

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// This regression needs two 257 MiB buffers. Avoid race detector shadow memory.
func TestLargeCompressedRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("large allocation")
	}
	const n = 257 << 20
	raw := bytes.Repeat([]byte{'x'}, n)
	raw[0], raw[n-1] = '"', '"'
	s := &Store{Max: n, Compress: true}
	ctx := context.Background()
	stored, err := s.Put(ctx, "test", raw)
	if err != nil || !IsCompressed(stored) {
		t.Fatalf("compress: %v", err)
	}
	s.Compress = false
	for _, limit := range []int{0, n - 1} {
		s.Max = limit
		if _, err := s.Get(ctx, stored); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("limit %d: %v", limit, err)
		}
	}
	s.Max = n
	got, err := s.Get(ctx, stored)
	if err != nil || !bytes.Equal(raw, got) {
		t.Fatalf("read after disabling compression: %v", err)
	}
	s.Max, s.Compress = 0, true
	if b, err := s.Put(ctx, "test", raw); err != nil || !bytes.Equal(b, raw) {
		t.Fatalf("without an explicit limit, oversized data should stay raw: %v", err)
	}
}
