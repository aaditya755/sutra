//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

// The default suite uses nginx. Inside the Compose network, opt in to
// addressing the two replicas explicitly, so each cache is exercised.
func accessServers() [2]string {
	if os.Getenv("SUTRA_E2E_DIRECT_ACCESS") == "1" {
		return [2]string{"http://sutra-1:7233", "http://sutra-2:7233"}
	}
	return [2]string{sutraURL, sutraURL}
}

type accessChange struct {
	method, path string
	body         any
}

type changeResult struct {
	code int
	data []byte
	err  error
}

func concurrentChanges(t *testing.T, root, admin string, changes ...accessChange) []changeResult {
	t.Helper()
	servers := accessServers()
	start := make(chan struct{})
	results := make([]changeResult, len(changes))
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i, c := range changes {
		wg.Go(func() {
			<-start
			code, data, err := callAPI(ctx, servers[i%2], c.method, root+c.path, admin, c.body)
			results[i] = changeResult{code, data, err}
		})
	}
	close(start)
	wg.Wait()
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("request %d: %v", i, r.err)
		}
	}
	return results
}

func checkAccessBoth(t *testing.T, root, path, key string, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	for i, server := range accessServers() {
		code, _, err := callAPI(ctx, server, "GET", root+path, key, nil)
		if err != nil || code != want {
			t.Fatalf("server %d GET %s: got %d, want %d, error %v", i+1, path, code, want, err)
		}
	}
}

func TestConcurrentKeyRotation(t *testing.T) {
	ns := fmt.Sprintf("rotation-%d", time.Now().UnixNano())
	root := "/api/v1/namespaces/" + ns
	actor, admin := newKey(t, ns, api.RoleAdmin)
	old, reader := newKey(t, ns, api.RoleReader)
	checkAccessBoth(t, root, "/stats", reader, 200)
	path := "/api-keys/" + old
	rotate := accessChange{"POST", path + "/replacement", map[string]any{"expires_at": time.Now().Add(time.Hour)}}
	var next api.CreateAPIKeyResponse
	for _, r := range concurrentChanges(t, root, admin, rotate, rotate, rotate, rotate) {
		switch r.code {
		case 200:
			if next.ID != "" || json.Unmarshal(r.data, &next) != nil || next.ID == "" || next.Key == "" {
				t.Fatal("expected exactly one usable replacement")
			}
		case 409:
		default:
			t.Fatalf("rotation returned %d", r.code)
		}
	}
	if next.ID == "" {
		t.Fatal("no successful rotation")
	}
	checkAccessBoth(t, root, "/stats", reader, 200)
	checkAccessBoth(t, root, "/stats", next.Key, 200)
	checkAccessBoth(t, root, "/api-keys", next.Key, 403)
	revoke := accessChange{"DELETE", path, nil}
	results := concurrentChanges(t, root, admin, revoke, revoke)
	a, b := results[0].code, results[1].code
	if !(a == 200 && b == 404 || a == 404 && b == 200) {
		t.Fatalf("revoke status codes %d and %d", a, b)
	}
	checkAccessBoth(t, root, "/stats", reader, 401)
	checkAccessBoth(t, root, "/stats", next.Key, 200)
	var total, replaced, revoked int
	err := db.QueryRow(bg, `SELECT count(*),
        count(*) FILTER(WHERE action='key.replace' AND target_id=$3 AND details->>'replaces_id'=$4::uuid::text AND details->>'role'='reader'),
        count(*) FILTER(WHERE action='key.revoke' AND target_id=$4)
        FROM security_events WHERE ns=$1 AND actor_key=$2`, ns, actor, next.ID, old).Scan(&total, &replaced, &revoked)
	if err != nil || total != 2 || replaced != 1 || revoked != 1 {
		t.Fatalf("audit total %d, replaced %d, revoked %d: %v", total, replaced, revoked, err)
	}
}

func TestConcurrentRoleRetirement(t *testing.T) {
	ns := fmt.Sprintf("retire-%d", time.Now().UnixNano())
	root := "/api/v1/namespaces/" + ns
	_, admin := newKey(t, ns, api.RoleAdmin)
	role := api.AccessRole{Name: "custom:monitor", Permissions: []string{"metadata"}, Queues: []string{"orders"}, WorkflowTypes: []string{"Invoice"}}
	if code, _ := call(t, "POST", root+"/roles", admin, role); code != 200 {
		t.Fatalf("create role: %d", code)
	}
	id, first := newKey(t, ns, role.Name)
	checkAccessBoth(t, root, "/metadata", first, 200)
	results := concurrentChanges(t, root, admin,
		accessChange{"POST", "/api-keys", api.CreateAPIKeyRequest{Name: "second", Role: role.Name}},
		accessChange{"DELETE", "/roles/" + role.Name, nil},
		accessChange{"POST", "/api-keys/" + id + "/replacement", map[string]any{"expires_at": time.Now().Add(time.Hour)}},
	)
	if results[1].code != 200 {
		t.Fatalf("retirement returned %d", results[1].code)
	}
	keys := []string{first}
	// A grant committed before retirement must be revoked in that transaction.
	// A grant serialized after retirement must be rejected.
	for i, rejected := range map[int]int{0: 400, 2: 409} {
		r := results[i]
		if r.code == rejected {
			continue
		}
		var k api.CreateAPIKeyResponse
		if r.code != 200 || json.Unmarshal(r.data, &k) != nil || k.Key == "" {
			t.Fatalf("grant %d status %d", i, r.code)
		}
		keys = append(keys, k.Key)
	}
	for _, k := range keys {
		checkAccessBoth(t, root, "/metadata", k, 401)
	}
	checkAccessBoth(t, root, "/roles", admin, 200)
	var issued, active, revoked int
	err := db.QueryRow(bg, `SELECT count(*),count(*) FILTER(WHERE revoked_at IS NULL),
        (SELECT (details->>'keys_revoked')::int FROM security_events WHERE ns=$1 AND action='role.retire')
        FROM api_keys WHERE ns=$1 AND role=$2`, ns, role.Name).Scan(&issued, &active, &revoked)
	if err != nil || issued != len(keys) || active != 0 || revoked != issued {
		t.Fatalf("issued %d, active %d, audited revocations %d: %v", issued, active, revoked, err)
	}
}

func TestConcurrentDeletionRecovery(t *testing.T) {
	ns := fmt.Sprintf("recovery-%d", time.Now().UnixNano())
	root := "/api/v1/namespaces/" + ns
	_, reader := newKey(t, ns, api.RoleReader)
	_, neighbor := newKey(t, ns+"-other", api.RoleReader)
	checkAccessBoth(t, root, "/stats", reader, 200)
	for _, days := range []int{-1, 91, 90} {
		want := 400
		if days == 90 {
			want = 200
		}
		policy := map[string]any{"confirm": ns, "protected": false, "recovery_days": days}
		if code, _ := call(t, "PUT", root+"/deletion-policy", adminKey, policy); code != want {
			t.Fatalf("window %d: got %d want %d", days, code, want)
		}
	}
	if code, _ := call(t, "DELETE", root, adminKey, map[string]string{"confirm": ns}); code != 202 {
		t.Fatalf("request deletion: %d", code)
	}
	checkAccessBoth(t, root, "/stats", reader, 401)
	checkAccessBoth(t, root+"-other", "/stats", neighbor, 200)
	var request string
	if err := db.QueryRow(bg, `SELECT deletion_id::text FROM namespaces WHERE name=$1 AND recovery_days=90 AND purge_after>now()+interval '89 days'`, ns).Scan(&request); err != nil {
		t.Fatal(err)
	}
	cancel := accessChange{"POST", "/cancel-deletion", map[string]string{"confirm": ns, "deletion_id": request}}
	results := concurrentChanges(t, root, adminKey, cancel, cancel)
	a, b := results[0].code, results[1].code
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("cancel status codes %d and %d", a, b)
	}
	checkAccessBoth(t, root, "/stats", reader, 401)
	_, fresh := newKey(t, ns, api.RoleReader)
	checkAccessBoth(t, root, "/stats", fresh, 200)
	checkAccessBoth(t, root+"-other", "/stats", neighbor, 200)
	if code, _ := call(t, "DELETE", root, adminKey, map[string]string{"confirm": ns}); code != 409 {
		t.Fatalf("restored protection: %d", code)
	}
	var policies, deletions, cancellations int
	err := db.QueryRow(bg, `SELECT count(*) FILTER(WHERE action='namespace.policy'),
        count(*) FILTER(WHERE action='namespace.delete' AND target_id=$2),
        count(*) FILTER(WHERE action='namespace.cancel' AND target_id=$2)
        FROM security_events WHERE ns=$1`, ns, request).Scan(&policies, &deletions, &cancellations)
	if err != nil || policies != 1 || deletions != 1 || cancellations != 1 {
		t.Fatalf("policy/deletion/cancellation events: %d/%d/%d: %v", policies, deletions, cancellations, err)
	}
}
