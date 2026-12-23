package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReceiver(t *testing.T) {
	f := &fixtures{deliveries: map[string]int{}}
	for _, tc := range []struct {
		key    string
		status int
	}{{"", 400}, {"a", 503}, {"a", 204}, {"b", 503}, {"a", 204}} {
		r := httptest.NewRequest("POST", "/", nil)
		r.Header.Set("Idempotency-Key", tc.key)
		w := httptest.NewRecorder()
		f.receive(w, r)
		if w.Code != tc.status {
			t.Fatalf("%q got %d want %d", tc.key, w.Code, tc.status)
		}
	}
}

func TestDelivery(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
		retry  bool
	}{{429, "", true}, {503, "", true}, {403, "rejected", false}, {204, "delivered", false}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status) }))
		got, err := deliverTo(server.URL)(context.Background(), "demo")
		server.Close()
		if got != tc.want || (err != nil) != tc.retry {
			t.Fatalf("HTTP %d returned %q, %v", tc.status, got, err)
		}
	}
}

func TestProviderGuards(t *testing.T) {
	ctx := context.Background()
	f := &fixtures{held: map[string]bool{}}
	if _, err := f.charge(ctx, "demo"); err == nil {
		t.Fatal("accepted unkeyed payment")
	}
	if _, err := countRows(ctx, "missing"); err == nil {
		t.Fatal("accepted missing file")
	}
	f.reserve(ctx, "a")
	f.reserve(ctx, "b")
	f.release(ctx, "a")
	f.release(ctx, "a")
	if len(f.held) != 1 || !f.held["b"] {
		t.Fatal("release affected another reservation")
	}
}
