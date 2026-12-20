//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestScopedRoles(t *testing.T) {
	ns := fmt.Sprintf("roles-%d", time.Now().UnixNano())
	root := "/api/v1/namespaces/" + ns
	want := func(method, path, key string, body any, status int) []byte {
		t.Helper()
		code, data := call(t, method, root+path, key, body)
		if code != status {
			t.Fatalf("%s %s: got %d want %d", method, path, code, status)
		}
		return data
	}
	decode := func(b []byte, out any) {
		t.Helper()
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	_, admin := newKey(t, ns, "admin")
	_, viewer := newKey(t, ns, "viewer")
	p := api.AccessRole{Name: "custom:payments", Permissions: []string{"metadata", "start", "signal", "cancel", "workflow.work", "activity.work"}, Queues: []string{"payments"}, WorkflowTypes: []string{"Invoice"}}
	want("POST", "/roles", viewer, p, 403)
	bad := p
	bad.Queues = nil
	want("POST", "/roles", admin, bad, 400)
	bad = p
	bad.Permissions = []string{"admin"}
	want("POST", "/roles", admin, bad, 400)
	want("POST", "/roles", admin, p, 200)
	want("POST", "/roles", admin, p, 409)
	want("GET", "/roles", admin, nil, 200)
	_, key := newKey(t, ns, p.Name)
	other := ns + "-other"
	_, otherAdmin := newKey(t, other, "admin")
	if code, _ := call(t, "POST", "/api/v1/namespaces/"+other+"/api-keys", otherAdmin, api.CreateAPIKeyRequest{Name: "a", Role: p.Name}); code != 400 {
		t.Fatalf("role outside namespace %d", code)
	}
	if code, _ := call(t, "GET", "/api/v1/namespaces/"+other+"/metadata", key, nil); code != 403 {
		t.Fatalf("cross namespace %d", code)
	}
	for _, k := range []string{viewer, key} {
		for _, path := range []string{"/roles", "/security-events", "/workflows", "/workflows/private/history/export", "/api-keys", "/schedules", "/queues", "/bulk-operations"} {
			want("GET", path, k, nil, 403)
		}
		want("POST", "/bulk-operations", k, nil, 403)
		want("POST", "/queues/refunds/workflow-tasks/poll", k, nil, 403)
	}
	start := func(id, q, typ, k string, status int) string {
		t.Helper()
		req := api.StartWorkflowRequest{WorkflowID: id, WorkflowType: typ, Queue: q, Input: json.RawMessage(`{"private":"sensitive"}`), RequestID: "unique-" + id}
		data := want("POST", "/workflows", k, req, status)
		if status != 200 {
			return ""
		}
		var res api.StartWorkflowResponse
		decode(data, &res)
		return res.RunID
	}
	start("wrong", "payments", "Other", key, 403)
	start("wrong", "refunds", "Invoice", key, 403)
	start("wrong", "payments", "Invoice", viewer, 403)
	foreign := start("foreign", "payments", "Other", admin, 200)
	start("offqueue", "refunds", "Invoice", admin, 200)
	start("foreign", "payments", "Invoice", key, 403)
	rid := start("private", "payments", "Invoice", key, 200)
	if got := start("private", "payments", "Invoice", key, 200); got != rid {
		t.Fatal("retry mismatch")
	}
	for _, k := range []string{viewer, key} {
		data := string(want("GET", "/metadata", k, nil, 200))
		if strings.Contains(data, "private") || strings.Contains(data, "sensitive") || strings.Contains(data, rid) || !strings.Contains(data, "Invoice") {
			t.Fatal("invalid metadata")
		}
		if k == key && (strings.Contains(data, "Other") || strings.Contains(data, "refunds")) {
			t.Fatal("scope mismatch")
		}
	}
	want("POST", "/workflows/foreign/runs/"+foreign+"/cancel", key, nil, 403)
	want("POST", "/workflows/private/cancel", key, nil, 403)
	want("POST", "/workflows/private/runs/"+rid+"/terminate", key, nil, 403)
	poll := api.PollRequest{WorkerID: "worker", StickyID: "ce1e6245-d064-42bd-943d-23f322e455cc"}
	var wf api.WorkflowTask
	decode(want("POST", "/queues/payments/workflow-tasks/poll", key, poll, 200), &wf)
	if wf.Run.RunID != rid {
		t.Fatal("received wrong workflow")
	}
	complete := fmt.Sprintf("/workflow-tasks/%d/complete", wf.TaskID)
	cmd := api.CompleteWorkflowTaskRequest{LeaseToken: wf.LeaseToken, TaskNumber: wf.TaskNumber, Commands: []api.Command{{Kind: api.CmdScheduleActivity, Seq: 1, Name: "Step", Activity: &api.ActivityOptions{Queue: "refunds"}}}}
	want("POST", complete, key, cmd, 403)
	cmd.Commands[0].Activity.Queue = "payments"
	want("POST", complete, key, cmd, 200)
	var act api.ActivityTask
	decode(want("POST", "/queues/payments/activity-tasks/poll", key, poll, 200), &act)
	if act.RunID != rid {
		t.Fatal("wrong activity")
	}
	want("POST", fmt.Sprintf("/activity-tasks/%d/complete", act.TaskID), key, map[string]any{"lease_token": act.LeaseToken, "result": true}, 200)
	want("POST", "/workflows/private/runs/"+rid+"/signals", key, map[string]string{"name": "go"}, 200)
	want("POST", "/workflows/private/runs/"+rid+"/cancel", key, nil, 200)
	want("DELETE", "/roles/"+p.Name, admin, nil, 200)
	want("GET", "/metadata", key, nil, 401)
	want("POST", "/roles", admin, p, 409)
	events := string(want("GET", "/security-events?action=role.retire", admin, nil, 200))
	if !strings.Contains(events, "role.retire") || strings.Contains(events, "key.create") || strings.Contains(events, key) {
		t.Fatal("audit filter or redaction")
	}
	want("GET", "/security-events?before=-1", admin, nil, 400)
	for id, run := range map[string]string{"private": rid, "foreign": foreign, "offqueue": ""} {
		path := "/workflows/" + id
		if run != "" {
			path += "/runs/" + run
		}
		want("POST", path+"/terminate", admin, nil, 200)
	}
}

// A new event arriving between pages must neither displace nor repeat an older event.
func TestSecurityEventPages(t *testing.T) {
	ns := fmt.Sprintf("pages-%d", time.Now().UnixNano())
	root := "/api/v1/namespaces/" + ns
	_, admin := newKey(t, ns, "admin")
	create := func(i int) {
		t.Helper()
		role := api.AccessRole{Name: fmt.Sprintf("custom:test-%d", i), Permissions: []string{"metadata"}, Queues: []string{"orders"}, WorkflowTypes: []string{"Invoice"}}
		if code, _ := call(t, "POST", root+"/roles", admin, role); code != 200 {
			t.Fatalf("create role %d returned %d", i, code)
		}
	}
	for i := range 51 {
		create(i)
	}
	type page struct {
		Events []struct {
			ID      int64
			Action  string
			Details struct{ Policy api.AccessRole }
		}
		Next int64
	}
	read := func(query string) page {
		t.Helper()
		code, data := call(t, "GET", root+"/security-events?action=role.create"+query, admin, nil)
		var p page
		if code != 200 || json.Unmarshal(data, &p) != nil {
			t.Fatalf("invalid event page, status %d", code)
		}
		return p
	}
	first := read("")
	if len(first.Events) != 50 || first.Next == 0 || first.Next != first.Events[49].ID {
		t.Fatal("expected 50 events and a cursor at the last event")
	}
	create(51)
	last := read(fmt.Sprintf("&before=%d", first.Next))
	if len(last.Events) != 1 || last.Next != 0 {
		t.Fatal("expected one final event and no further cursor")
	}
	for i, e := range append(first.Events, last.Events...) {
		if e.Action != "role.create" || e.Details.Policy.Name != fmt.Sprintf("custom:test-%d", 50-i) {
			t.Fatalf("wrong event at position %d", i)
		}
	}
}

// Filtering must precede the monitor limit. Newer, unrelated runs must not
// displace matching rows or change the shape of the response.
func TestScopedMonitorWindow(t *testing.T) {
	ns := fmt.Sprintf("monitor-%d", time.Now().UnixNano())
	root := "/api/v1/namespaces/" + ns
	_, admin := newKey(t, ns, "admin")
	_, viewer := newKey(t, ns, "viewer")
	role := api.AccessRole{Name: "custom:watch", Permissions: []string{"metadata"}, Queues: []string{"orders"}, WorkflowTypes: []string{"Invoice"}}
	if code, _ := call(t, "POST", root+"/roles", admin, role); code != 200 {
		t.Fatalf("create role: %d", code)
	}
	_, watch := newKey(t, ns, role.Name)
	// The oldest allowed run failed. The next 500 succeeded. The newest
	// two differ from the allowed queue or type only by case.
	_, err := db.Exec(bg, `INSERT INTO runs(run_id,ns,workflow_id,workflow_type,queue,status,created_at,closed_at)
        SELECT gen_random_uuid(),$1,'private-'||i,
        CASE WHEN i=502 THEN 'invoice' ELSE 'Invoice' END,
        CASE WHEN i=503 THEN 'Orders' ELSE 'orders' END,
        CASE WHEN i=1 THEN 'FAILED' ELSE 'COMPLETED' END,
        now()-(504-i)*interval '1 second',now()
        FROM generate_series(1,503) i`, ns)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		key      string
		expected map[string]int
	}{
		{viewer, map[string]int{"orders/Invoice": 498, "orders/invoice": 1, "Orders/Invoice": 1}},
		{watch, map[string]int{"orders/Invoice": 500}},
	} {
		code, data := call(t, "GET", root+"/metadata", tc.key, nil)
		var envelope map[string][]map[string]any
		if code != 200 || json.Unmarshal(data, &envelope) != nil || len(envelope) != 1 || len(envelope["counts"]) != len(tc.expected) {
			t.Fatalf("unexpected monitor response, HTTP %d", code)
		}
		for _, row := range envelope["counts"] {
			group := fmt.Sprintf("%s/%s", row["queue"], row["workflow_type"])
			want, ok := tc.expected[group]
			if !ok || len(row) != 4 || row["status"] != "COMPLETED" || row["count"] != float64(want) {
				t.Fatalf("unexpected monitor fields or count for %s", group)
			}
			delete(tc.expected, group)
		}
		for _, path := range []string{"/workflows", "/workflows/private-1", "/workflows/private-1/history/export", "/security-events"} {
			if code, _ := call(t, "GET", root+path, tc.key, nil); code != 403 {
				t.Fatalf("monitor GET %s returned %d", path, code)
			}
		}
	}
}

// Two parent queues send work to the same activity queue. The first ready
// task belongs to the other parent, and must remain available to its worker.
func TestScopedActivityQueues(t *testing.T) {
	ns := fmt.Sprintf("routing-%d", time.Now().UnixNano())
	root := "/api/v1/namespaces/" + ns
	_, admin := newKey(t, ns, "admin")
	post := func(path, key string, body any, want int, out any) {
		t.Helper()
		code, data := call(t, "POST", root+path, key, body)
		if code != want {
			t.Fatalf("POST %s: got %d want %d", path, code, want)
		}
		if out != nil && json.Unmarshal(data, out) != nil {
			t.Fatalf("invalid response from %s", path)
		}
	}
	poll := api.PollRequest{WorkerID: "routing"}
	for _, q := range []string{"returns", "orders"} {
		post("/workflows", admin, api.StartWorkflowRequest{WorkflowID: q, WorkflowType: "Invoice", Queue: q}, 200, nil)
		t.Cleanup(func() { call(t, "POST", root+"/workflows/"+q+"/terminate", admin, nil) })
		var wf api.WorkflowTask
		post("/queues/"+q+"/workflow-tasks/poll", admin, poll, 200, &wf)
		cmd := api.Command{Kind: api.CmdScheduleActivity, Seq: 1, Name: "Step", Activity: &api.ActivityOptions{Queue: "shared", StartToClose: api.Duration(time.Minute)}}
		post(fmt.Sprintf("/workflow-tasks/%d/complete", wf.TaskID), admin, api.CompleteWorkflowTaskRequest{LeaseToken: wf.LeaseToken, TaskNumber: wf.TaskNumber, Commands: []api.Command{cmd}}, 200, nil)
	}
	role := api.AccessRole{Name: "custom:fulfill", Permissions: []string{"activity.work"}, Queues: []string{"orders", "shared"}, WorkflowTypes: []string{"Invoice"}}
	post("/roles", admin, role, 200, nil)
	_, worker := newKey(t, ns, role.Name)
	post("/queues/orders/workflow-tasks/poll", worker, poll, 403, nil)
	post("/queues/returns/activity-tasks/poll", worker, poll, 403, nil)
	checkAccessBoth(t, root, "/metadata", worker, 403)
	var allowed, other api.ActivityTask
	post("/queues/shared/activity-tasks/poll", worker, poll, 200, &allowed)
	post("/queues/shared/activity-tasks/poll", admin, poll, 200, &other)
	if allowed.WorkflowID != "orders" || other.WorkflowID != "returns" {
		t.Fatal("activity claims did not honor parent queue scope")
	}
	for _, task := range []api.ActivityTask{allowed, other} {
		path := fmt.Sprintf("/activity-tasks/%d", task.TaskID)
		owner := worker
		if task.WorkflowID == "returns" {
			owner = admin
			post(path+"/heartbeat", worker, api.HeartbeatRequest{LeaseToken: task.LeaseToken}, 403, nil)
			post(path+"/complete", worker, api.CompleteActivityRequest{LeaseToken: task.LeaseToken}, 403, nil)
		}
		post(path+"/heartbeat", owner, api.HeartbeatRequest{LeaseToken: task.LeaseToken}, 200, nil)
		post(path+"/complete", owner, api.CompleteActivityRequest{LeaseToken: task.LeaseToken}, 200, nil)
	}
}
