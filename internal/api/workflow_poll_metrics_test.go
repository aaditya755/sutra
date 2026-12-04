package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/metrics"
	sutraapi "github.com/debrajrout/sutra/sdk/api"
)

func TestWorkflowPollMetrics(t *testing.T) {
	task := &engine.PreparedWorkflowTask{
		Task:        sutraapi.WorkflowTask{TaskID: 1, Signals: []sutraapi.Signal{{Name: "sample", Payload: json.RawMessage(`"data"`)}}},
		JournalLoad: 2 * time.Millisecond, PayloadResolution: 3 * time.Millisecond,
	}
	invalid := &engine.PreparedWorkflowTask{Task: sutraapi.WorkflowTask{Signals: []sutraapi.Signal{{Payload: json.RawMessage(`{`)}}}}
	for _, tc := range []struct {
		name    string
		task    *engine.PreparedWorkflowTask
		err     error
		compact bool
		write   func([]byte, context.CancelFunc) (int, error)
		status  int
		record  bool
	}{
		{name: "compact", task: task, compact: true, status: 200, record: true},
		{name: "legacy", task: task, status: 200, record: true},
		{name: "idle", compact: true, status: 204},
		{name: "claim error", err: &engine.Error{Code: engine.CodeBadRequest}, status: 400},
		{name: "encoding error", task: invalid, status: 200},
		{name: "write error", task: task, write: func(_ []byte, _ context.CancelFunc) (int, error) { return 0, io.ErrClosedPipe }, status: 200},
		{name: "short write", task: task, write: func(p []byte, _ context.CancelFunc) (int, error) { return len(p) - 1, nil }, status: 200},
		{name: "canceled during write", task: task, write: func(p []byte, cancel context.CancelFunc) (int, error) { cancel(); return len(p), nil }, status: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := "legacy"
			if tc.compact {
				format = "compact"
			}
			observers := []prometheus.Observer{
				metrics.WorkflowPollResponseBytes.WithLabelValues(format),
				metrics.WorkflowPollPrepareDuration.WithLabelValues(format, "journal_load"),
				metrics.WorkflowPollPrepareDuration.WithLabelValues(format, "payload_resolution"),
			}
			before := pollMetricSamples(t, observers)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/poll", nil)
			rec := httptest.NewRecorder()
			var writer http.ResponseWriter = rec
			if tc.write != nil {
				writer = pollTestWriter{ResponseWriter: rec, write: func(p []byte) (int, error) { return tc.write(p, cancel) }}
			}
			(&Handler{}).replyWorkflowPoll(writer, req, "default", tc.task, tc.err, tc.compact)
			if result := rec.Result(); result.StatusCode != tc.status {
				t.Errorf("status=%d, want %d", result.StatusCode, tc.status)
			}
			if tc.record && !json.Valid(rec.Body.Bytes()) {
				t.Fatalf("invalid task response: %s", rec.Body)
			}
			wantCount := uint64(0)
			wantSums := [3]float64{}
			if tc.record {
				wantCount = 1
				wantSums = [3]float64{float64(rec.Body.Len()), task.JournalLoad.Seconds(), task.PayloadResolution.Seconds()}
			}
			for i, sample := range pollMetricSamples(t, observers) {
				count := sample.GetSampleCount() - before[i].GetSampleCount()
				sum := sample.GetSampleSum() - before[i].GetSampleSum()
				if count != wantCount || sum != wantSums[i] {
					t.Errorf("observation %d: count=%d sum=%g, want %d/%g", i, count, sum, wantCount, wantSums[i])
				}
			}
		})
	}
}

func pollMetricSamples(t *testing.T, observers []prometheus.Observer) []*dto.Histogram {
	t.Helper()
	samples := make([]*dto.Histogram, 0, len(observers))
	for i, observer := range observers {
		var metric dto.Metric
		if err := observer.(prometheus.Metric).Write(&metric); err != nil || metric.Histogram == nil {
			t.Fatal(fmt.Errorf("read histogram %d: %v", i, err))
		}
		samples = append(samples, metric.Histogram)
	}
	return samples
}

type pollTestWriter struct {
	http.ResponseWriter
	write func([]byte) (int, error)
}

func (w pollTestWriter) Write(p []byte) (int, error) { return w.write(p) }
