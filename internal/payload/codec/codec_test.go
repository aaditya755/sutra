package codec

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func orderJSON(n int) []byte {
	type item struct {
		SKU   string  `json:"sku"`
		Qty   int     `json:"qty"`
		Price float64 `json:"price"`
	}
	var items []item
	for i := 0; len(items) < n; i++ {
		items = append(items, item{SKU: fmt.Sprintf("SKU-%05d", i*7919%20000), Qty: i%5 + 1, Price: float64(i*31%100000) / 100})
	}
	b, _ := json.Marshal(map[string]any{"order_id": "ord-1", "items": items})
	return b
}

func randomJSON(n int) []byte {
	raw := make([]byte, n)
	rand.Read(raw)
	b, _ := json.Marshal(map[string]string{"data": base64.StdEncoding.EncodeToString(raw)})
	return b
}

func TestCompressRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name       string
		in         []byte
		compressed bool
	}{
		{"empty", nil, false},
		{"tiny", []byte(`{"a":1}`), false},
		{"just under the minimum", bytes.Repeat([]byte("a"), CompressMin-1), false},
		{"at the minimum, compressible", bytes.Repeat([]byte("a"), CompressMin), true},
		{"order 16 KB", orderJSON(500), true},
		{"order about 10 MB", orderJSON(240000), true},
		{"random data is kept as is", randomJSON(64 << 10), false},
		{"a GCS reference is kept as is", makeRef("payloads/ns/2026-12-15/" + strings.Repeat("x", 400)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := Compress(tc.in)
			if IsCompressed(out) != tc.compressed {
				t.Fatalf("compressed = %v, want %v (in %d bytes, out %d)", IsCompressed(out), tc.compressed, len(tc.in), len(out))
			}
			if tc.compressed && len(out) >= len(tc.in) {
				t.Fatalf("compressed form is not smaller: %d >= %d", len(out), len(tc.in))
			}
			if !tc.compressed && !bytes.Equal(out, tc.in) {
				t.Fatal("an uncompressed value must be returned unchanged")
			}
			back, err := Decompress(out, 12<<20)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(back, tc.in) {
				t.Fatalf("round trip changed the payload (%d -> %d bytes)", len(tc.in), len(back))
			}
			if again := Compress(out); !bytes.Equal(again, out) {
				t.Fatal("compressing a stored value twice must be a no-op")
			}
		})
	}
}

// Raw JSON and references are never mistaken for compressed values, and the two
// prefixes are the same length so SQL's substring(col FOR 11) ref check stays exact.
func TestPrefixesAreDistinct(t *testing.T) {
	if len(zstdPrefix) != len(refPrefix) || len(zstdPrefix) != 11 {
		t.Fatalf("prefix lengths %d and %d, want 11", len(zstdPrefix), len(refPrefix))
	}
	for _, b := range [][]byte{[]byte(`"x"`), []byte(`{}`), []byte(`null`), makeRef("o")} {
		if IsCompressed(b) {
			t.Fatalf("%q looks compressed", b)
		}
	}
	if isRef(Compress(orderJSON(500))) {
		t.Fatal("a compressed value looks like a reference")
	}
}

func TestDecompressRefusesBadInput(t *testing.T) {
	good := Compress(orderJSON(2000))
	if !IsCompressed(good) {
		t.Fatal("setup: not compressed")
	}
	full, _ := Decompress(good, 0)

	t.Run("over the limit", func(t *testing.T) {
		if _, err := Decompress(good, len(full)-1); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("got %v, want ErrCorrupt", err)
		}
		if _, err := Decompress(good, len(full)); err != nil {
			t.Fatalf("exactly at the limit: %v", err)
		}
	})
	t.Run("truncated", func(t *testing.T) {
		if _, err := Decompress(good[:len(good)-10], 0); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("got %v, want ErrCorrupt", err)
		}
	})
	t.Run("flipped byte", func(t *testing.T) {
		bad := append([]byte{}, good...)
		bad[len(bad)/2] ^= 0xff
		if out, err := Decompress(bad, 0); err == nil && bytes.Equal(out, full) {
			t.Fatal("a damaged frame decoded to the original")
		}
	})
	t.Run("prefix only", func(t *testing.T) {
		if _, err := Decompress(zstdPrefix, 0); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("got %v, want ErrCorrupt", err)
		}
	})
	t.Run("raw and refs pass through", func(t *testing.T) {
		for _, b := range [][]byte{nil, []byte(`{"a":1}`), makeRef("payloads/x")} {
			out, err := Decompress(b, 1)
			if err != nil || !bytes.Equal(out, b) {
				t.Fatalf("%q: %q %v", b, out, err)
			}
		}
	})
}

func TestCompressConcurrent(t *testing.T) {
	in := orderJSON(800)
	done := make(chan error, 32)
	for g := 0; g < 32; g++ {
		go func() {
			for i := 0; i < 50; i++ {
				out, err := Decompress(Compress(in), 0)
				if err != nil || !bytes.Equal(out, in) {
					done <- fmt.Errorf("round trip failed: %v", err)
					return
				}
			}
			done <- nil
		}()
	}
	for g := 0; g < 32; g++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func BenchmarkCompress16K(b *testing.B) {
	in := orderJSON(500)
	b.SetBytes(int64(len(in)))
	for b.Loop() {
		Compress(in)
	}
}

func BenchmarkDecompress16K(b *testing.B) {
	in := Compress(orderJSON(500))
	b.SetBytes(int64(len(orderJSON(500))))
	for b.Loop() {
		Decompress(in, 0)
	}
}

func makeRef(name string) []byte { return append(append([]byte{}, refPrefix...), name...) }

func TestExtraFrameRejected(t *testing.T) {
	b := Compress(orderJSON(500))
	double := append(bytes.Clone(b), b[len(zstdPrefix):]...)
	if _, err := Decompress(double, 2*RawSize(b)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("unexpected second frame: %v", err)
	}
}
