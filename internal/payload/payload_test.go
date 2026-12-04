package payload

import (
	"context"
	"testing"
)

func TestInlineWithoutBucket(t *testing.T) {
	s, _ := New(context.Background(), "", 4, 10)
	got, err := s.Put(context.Background(), "ns", []byte(`"abcdefgh"`))
	if err != nil || string(got) != `"abcdefgh"` || IsRef(got) {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := s.Put(context.Background(), "ns", []byte(`"0123456789abc"`)); err != ErrTooLarge {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
	back, _ := s.Get(context.Background(), got)
	if string(back) != `"abcdefgh"` {
		t.Fatal(string(back))
	}
}

func TestRefNeverLooksLikeJSON(t *testing.T) {
	if IsRef([]byte(`{"x":1}`)) || IsRef([]byte(`"\u0000sutra-ref:"`)) {
		t.Fatal("JSON must not look like a reference")
	}
}
