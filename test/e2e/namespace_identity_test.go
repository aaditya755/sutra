//go:build e2e

package e2e

import (
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

// Public requests still address namespaces by name. The same queue name in
// two namespaces must resolve to distinct, stable internal IDs.
func TestNamespaceIdentity(t *testing.T) {
	names := []string{uniq(t) + "-a", uniq(t) + "-b"}
	type snapshot struct {
		id               int64
		created, updated time.Time
		limit            int
	}
	read := func(ns string) snapshot {
		t.Helper()
		var s snapshot
		err := db.QueryRow(bg, `SELECT n.id,q.created_at,q.updated_at,q.max_running
            FROM namespaces n JOIN queues q ON q.namespace_id=n.id
            JOIN concurrency_groups g ON g.namespace_id=n.id
            JOIN api_keys k ON k.namespace_id=n.id
            WHERE n.name=$1 AND q.name='shared' AND g.key='shared' AND k.revoked_at IS NULL`, ns).
			Scan(&s.id, &s.created, &s.updated, &s.limit)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	put := func(ns, path string, limit int) {
		t.Helper()
		code, data := call(t, "PUT", "/api/v1/namespaces/"+ns+"/"+path+"/shared", adminKey, map[string]int{"max_running": limit})
		if code != 200 {
			t.Fatalf("%d %s", code, data)
		}
	}
	for _, ns := range names {
		newKey(t, ns, api.RoleWorker)
		put(ns, "queues", 1)
		put(ns, "concurrency-groups", 1)
	}
	a, b := read(names[0]), read(names[1])
	put(names[0], "queues", 2)
	changed := read(names[0])
	if a.id == b.id || changed.id != a.id || changed.limit != 2 || !changed.created.Equal(a.created) || !changed.updated.After(a.updated) || read(names[1]) != b {
		t.Fatalf("before %+v %+v, after %+v %+v", a, b, changed, read(names[1]))
	}
}
