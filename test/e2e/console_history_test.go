//go:build e2e

package e2e

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/debrajrout/sutra/sdk/api"
)

func TestConsoleHistoryAndRunScopedActions(t *testing.T) {
	id := uniq(t)
	run := start(t, uniq(t), id, "Review", "run input")
	base := "/sutra-con/api/v1/namespaces/default/workflows/" + id
	target := "?run_id=" + run.RunID
	for _, op := range []string{"signals", "cancel", "terminate", "retry-task"} {
		code, body := call(t, "POST", base+"/runs/"+uuid.NewString()+"/"+op, adminKey, map[string]string{"name": "approved", "reason": "operator test"})
		if code != 409 {
			t.Fatalf("%s against another run returned %d: %s", op, code, body)
		}
	}

	if _, err := db.Exec(bg, `INSERT INTO steps(run_id,seq,kind,name,status,input,options) VALUES($1,1,'activity','invoice','SCHEDULED','42','{"queue":"billing","schedule_to_close":"1h"}')`, run.RunID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(bg, `INSERT INTO tasks(ns,queue,kind,run_id,seq) VALUES('default','billing','activity',$1,1)`, run.RunID); err != nil {
		t.Fatal(err)
	}

	get := func(path string, out any) {
		t.Helper()
		code, body := call(t, "GET", base+path, adminKey, nil)
		if code != 200 {
			t.Fatalf("GET %s: %d: %s", path, code, body)
		}
		if err := json.Unmarshal(body, out); err != nil {
			t.Fatal(err)
		}
	}
	// Two replicas can observe the same assignments. Inspect persisted leases so
	// this view is independent of which replica serves the HTTP request.
	if _, err := db.Exec(bg, `UPDATE tasks SET lease_owner=$2, lease_token=gen_random_uuid(), lease_expires_at=now()+interval '1 hour' WHERE run_id=$1 AND kind='activity'`, run.RunID, id); err != nil {
		t.Fatal(err)
	}
	checkWorker := func(want bool) {
		t.Helper()
		code, data := call(t, "GET", "/sutra-con/api/v1/namespaces/default/workers", adminKey, nil)
		var response struct {
			Workers []api.WorkerLoad `json:"workers"`
		}
		if code != 200 || json.Unmarshal(data, &response) != nil {
			t.Fatalf("worker read: %d %s", code, data)
		}
		found := false
		for _, worker := range response.Workers {
			if worker.Worker == id {
				found = true
				if worker.Queue != "billing" || worker.ActivityTasks != 1 || worker.WorkflowTasks != 0 {
					t.Fatalf("wrong assignment: %+v", worker)
				}
			}
		}
		if found != want {
			t.Fatalf("worker present = %v, want %v", found, want)
		}
	}
	checkWorker(true)
	var header, input api.Run
	get(target+"&view=summary", &header)
	get(target+"&view=input", &input)
	if header.RunID != run.RunID || header.Input != nil || string(input.Input) != `"run input"` {
		t.Fatal("run header and input projections disagree with the execution")
	}
	var summary, full api.HistoryResponse
	get("/history"+target+"&view=summary", &summary)
	get("/history"+target, &full)
	if len(summary.Steps) != 1 || summary.Steps[0].Input != nil || summary.Run.Input != nil || summary.PendingActivities[1].ScheduleDeadline == nil {
		t.Fatal("summary must omit payloads and expose the pending deadline")
	}
	if len(full.Steps) != 1 || string(full.Steps[0].Input) != "42" || full.Run.Input == nil {
		t.Fatal("full history lost its payloads")
	}
	var step api.Step
	get("/steps/1"+target, &step)
	if string(step.Input) != "42" || step.ActivityOptions == nil || step.ActivityOptions.Queue != "billing" {
		t.Fatalf("incomplete step: %+v", step)
	}
	if code, _ := call(t, "GET", base+"/steps/2"+target, adminKey, nil); code != 404 {
		t.Fatalf("missing step returned %d", code)
	}
	if code, _ := call(t, "POST", base+"/runs/"+run.RunID+"/terminate", adminKey, map[string]string{"reason": "test complete"}); code != 200 {
		t.Fatalf("matching run returned %d", code)
	}
	checkWorker(false)
}
