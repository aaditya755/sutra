package sutra

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestExpiredActivityDeliverySkipsUserCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("expired delivery reported a result to %s", r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := NewClient(ClientOptions{URL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	w := NewWorker(client, "q", WorkerOptions{})
	RegisterActivity(w, "side-effect", func(context.Context, string) (string, error) {
		t.Fatal("expired delivery invoked user code")
		return "", nil
	})
	past := time.Now().Add(-time.Second)
	w.runActivityTask(&api.ActivityTask{Name: "side-effect", TaskID: 1, Deadline: &past})
}
