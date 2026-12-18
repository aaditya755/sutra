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
