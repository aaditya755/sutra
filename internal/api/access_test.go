package api

import (
	"net/http/httptest"
	"testing"

	"github.com/debrajrout/sutra/internal/auth"
	"github.com/debrajrout/sutra/sdk/api"
)

func TestScopedCommands(t *testing.T) {
	p := &api.AccessRole{Name: "custom:orders", Permissions: []string{"workflow.work"}, Queues: []string{"orders"}, WorkflowTypes: []string{"Purchase"}}
	r := httptest.NewRequest("POST", "/", nil)
	r = r.WithContext(auth.With(r.Context(), &auth.Identity{Namespace: "shop", Role: p.Name, Policy: p}))
	for _, tc := range []struct {
		cmd   api.Command
		allow bool
	}{
		{api.Command{Kind: api.CmdStartChild, Child: &api.ChildOptions{}, Name: "Purchase"}, true},
		{api.Command{Kind: api.CmdStartChild, Child: &api.ChildOptions{Queue: "returns"}, Name: "Purchase"}, false},
		{api.Command{Kind: api.CmdStartChild, Child: &api.ChildOptions{}, Name: "Refund"}, false},
		{api.Command{Kind: api.CmdScheduleActivity, Activity: &api.ActivityOptions{Queue: "returns"}}, false},
		{api.Command{Kind: "unrecognized"}, false},
	} {
		if commandsAllowed(r, []api.Command{{Kind: api.CmdSetTags}, tc.cmd}) != tc.allow {
			t.Errorf("unexpected decision for %v", tc.cmd)
		}
	}
}

func TestViewerDecisions(t *testing.T) {
	id := &auth.Identity{Namespace: "billing", Role: api.RoleViewer}
	if !id.Allows("billing", "metadata") || id.Allows("other", "metadata") {
		t.Fatal("metadata scope")
	}
	for _, action := range []string{"read", "admin", "client", "worker", "unknown"} {
		if id.Allows("billing", action) {
			t.Fatalf("viewer granted %s", action)
		}
	}
}
