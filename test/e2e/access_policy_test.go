//go:build e2e

package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/auth"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

func allowImmediateDeletion(t *testing.T, ns string) {
	t.Helper()
	code, b := call(t, "PUT", "/api/v1/namespaces/"+ns+"/deletion-policy", adminKey, map[string]any{"confirm": ns, "protected": false, "recovery_days": 0})
	if code != 200 {
		t.Fatalf("configure test cleanup: %d %s", code, b)
	}
}

func TestAccessPolicy(t *testing.T) {
	ns := fmt.Sprintf("policy-%d", time.Now().UnixNano())
	root := "/api/v1/namespaces/" + ns
	expect := func(method, path, key string, body any, want int) []byte {
		t.Helper()
		code, b := call(t, method, root+path, key, body)
		if code != want {
			t.Fatalf("%s %s: got %d want %d", method, path, code, want)
		}
		return b
	}
	_, scoped := newKey(t, ns, api.RoleAdmin)
	id, reader := newKey(t, ns, api.RoleReader)
	expect("GET", "/stats", reader, nil, 200)
	expect("POST", "/workflows", reader, nil, 403)
	expect("GET", "/api-keys", reader, nil, 403)
	confirm := map[string]string{"confirm": ns}
	policy := map[string]any{"protected": false, "confirm": ns, "recovery_days": 7}
	expect("PUT", "/deletion-policy", scoped, policy, 403)
	expect("PUT", "/deletion-policy", adminKey, confirm, 400)
	expect("DELETE", "", adminKey, confirm, 409)
	expect("GET", "/stats", reader, nil, 200)
	rotation := "/api-keys/" + id + "/replacement"
	replacement := map[string]any{"expires_at": time.Now().Add(time.Hour)}
	expect("POST", rotation, reader, replacement, 403)
	var next api.CreateAPIKeyResponse
	if err := json.Unmarshal(expect("POST", rotation, scoped, replacement, 200), &next); err != nil {
		t.Fatal(err)
	}
	expect("POST", rotation, scoped, replacement, 409)
	expect("GET", "/stats", next.Key, nil, 200)
	expect("POST", "/workflows", next.Key, nil, 403)
	expect("GET", "/stats", reader, nil, 200)
	expect("DELETE", "/api-keys/"+id, scoped, nil, 200)
	expect("GET", "/stats", next.Key, nil, 200)
	expect("POST", rotation, scoped, replacement, 404)
	for range 4 {
		expect("GET", "/stats", reader, nil, 401)
	}
	req := map[string]any{"role": "reader", "name": "temporary"}
	expect("POST", "/api-keys/expiring", scoped, req, 400)
	req["expires_at"] = time.Now().Add(-time.Hour)
	expect("POST", "/api-keys/expiring", scoped, req, 400)
	req["expires_at"] = time.Now().Add(time.Hour)
	var key api.CreateAPIKeyResponse
	if err := json.Unmarshal(expect("POST", "/api-keys/expiring", scoped, req, 200), &key); err != nil {
		t.Fatal(err)
	}
	checkAccessBoth(t, root, "/stats", key.Key, 200)
	if _, err := db.Exec(bg, "UPDATE api_keys SET expires_at=clock_timestamp() WHERE id=$1", key.ID); err != nil {
		t.Fatal(err)
	}
	checkAccessBoth(t, root, "/stats", key.Key, 401)
	expect("POST", "/api-keys/"+key.ID+"/replacement", scoped, replacement, 404)
	checkAccessBoth(t, root, "/stats", next.Key, 200)
	expect("PUT", "/deletion-policy", adminKey, policy, 200)
	expect("DELETE", "", adminKey, confirm, 202)
	var request string
	var deadline time.Time
	if err := db.QueryRow(bg, `SELECT deletion_id::text,purge_after FROM namespaces WHERE name=$1 AND purge_after > now()+interval '6 days'`, ns).Scan(&request, &deadline); err != nil {
		t.Fatal(err)
	}
	expect("GET", "/stats", scoped, nil, 401)
	expect("POST", "/workflows", adminKey, nil, 409)
	expect("DELETE", "", adminKey, confirm, 202)
	cancel := map[string]string{"confirm": ns, "deletion_id": uuid.NewString()}
	expect("POST", "/cancel-deletion", adminKey, cancel, 409)
	cancel["deletion_id"] = request
	expect("POST", "/cancel-deletion", adminKey, cancel, 200)
	expect("POST", "/cancel-deletion", adminKey, cancel, 409)
	expect("GET", "/stats", adminKey, nil, 200)
	expect("GET", "/stats", scoped, nil, 401)
	expect("DELETE", "", adminKey, confirm, 409)
	var n int
	if err := db.QueryRow(bg, `SELECT count(*) FROM security_events WHERE ns=$1 AND action IN ('key.create','key.replace','key.revoke','namespace.policy','namespace.delete','namespace.cancel') AND namespace_id IS NOT NULL`, ns).Scan(&n); err != nil || n != 8 {
		t.Fatalf("events %d %v", n, err)
	}
}

// Hold two independent caches warm across a committed revocation. This does
// not depend on the load balancer selecting a particular replica.
func TestAccessPolicyReplicaRefresh(t *testing.T) {
	ns := fmt.Sprintf("replicas-%d", time.Now().UnixNano())
	id, key := newKey(t, ns, api.RoleReader)
	req := httptest.NewRequest("GET", "/api/v1/whoami", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	a := &auth.Checker{DB: &store.DB{Pool: db}, CacheTTL: time.Hour}
	b := &auth.Checker{DB: &store.DB{Pool: db}, CacheTTL: time.Hour}
	for _, c := range []*auth.Checker{a, b} {
		if who, err := c.Identify(req); err != nil || who.Namespace != ns {
			t.Fatalf("initial lookup %v", err)
		}
	}
	if code, _ := call(t, "DELETE", "/api/v1/namespaces/"+ns+"/api-keys/"+id, adminKey, nil); code != 200 {
		t.Fatalf("revoke %d", code)
	}
	for _, c := range []*auth.Checker{a, b} {
		if _, err := c.Identify(req); !errors.Is(err, auth.ErrBadKey) {
			t.Fatalf("cached key after revocation %v", err)
		}
	}
}
