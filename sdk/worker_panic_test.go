package sutra

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestWorkerRecoversHandlerPanics(t *testing.T) {
	t.Run("activity", func(t *testing.T) {
		def := activityDef{run: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			panic("activity broke")
		}}
		out, err := safeRun(context.Background(), def, nil)
		var failure *api.Error
		if out != nil || !errors.As(err, &failure) || failure.Type != "Panic" || failure.Message != "activity broke" || failure.NonRetryable {
			t.Fatalf("unexpected activity panic result: %s, %v", out, err)
		}
	})

	for _, name := range []string{"workflow", "sutra.Go"} {
		t.Run(name, func(t *testing.T) {
			def := workflowDef{run: func(ctx Context, _ json.RawMessage) (json.RawMessage, error) {
				if name == "sutra.Go" {
					Go(ctx, func(Context) { panic("branch broke") })
					Await(ctx, func() bool { return false })
				}
				panic("workflow broke")
			}}
			req, failure := replay(def, &api.WorkflowTask{TaskNumber: 1})
			want := "workflow broke"
			if name == "sutra.Go" {
				want = "branch broke"
			}
			if req != nil || failure == nil || failure.Type != "Panic" || !strings.Contains(failure.Message, want) {
				t.Fatalf("unexpected replay result: %+v, %+v", req, failure)
			}
		})
	}
}
