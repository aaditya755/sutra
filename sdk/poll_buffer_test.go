package sutra

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestPollBufferOwnership(t *testing.T) {
	for i := range 16 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			var tasks [24]api.WorkflowTask
			for j := range tasks {
				body := fmt.Sprintf(`{"steps":[{"seq":1,"output":{"value":%d}}]}`, i*100+j)
				if err := readWorkflowPoll(strings.NewReader(body), &tasks[j]); err != nil {
					t.Fatal(err)
				}
			}
			for j, task := range tasks {
				want := fmt.Sprintf(`{"value":%d}`, i*100+j)
				if len(task.Steps) != 1 || string(task.Steps[0].Output) != want {
					t.Fatalf("poll %d changed after reuse", j)
				}
			}
		})
	}
}

func TestPollBufferReadErrors(t *testing.T) {
	var task api.WorkflowTask
	body := io.MultiReader(strings.NewReader(`{"task_id":2}`), iotest.ErrReader(io.ErrUnexpectedEOF))
	if err := readWorkflowPoll(body, &task); !errors.Is(err, io.ErrUnexpectedEOF) || task.TaskID != 0 {
		t.Fatalf("partial read returned %v, task ID %d", err, task.TaskID)
	}
	for _, malformed := range []string{`{"task_id":`, `{}{}`} {
		if err := readWorkflowPoll(strings.NewReader(malformed), &task); err == nil {
			t.Fatal("accepted invalid response")
		}
	}
	for _, body := range []string{"", strings.Repeat(" ", 1<<20) + `{"task_id":3}`, `{"task_id":4}`} {
		if err := readWorkflowPoll(strings.NewReader(body), &task); err != nil {
			t.Fatal(err)
		}
	}
	if task.TaskID != 4 {
		t.Fatalf("unexpected task ID %d", task.TaskID)
	}
}
