package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/debrajrout/sutra/migrations"
)

// Run the actual migration runner on an independent pre-upgrade database.
func TestNamespaceIdentityUpgradeDB(t *testing.T) {
	dsn := os.Getenv("SUTRA_TEST_DB")
	if dsn == "" {
		t.Skip("SUTRA_TEST_DB not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	name := "sutra_upgrade_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name); err != nil {
			t.Error(err)
		}
	}()
	db, err := Open(ctx, replaceDBName(dsn, name), 8, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	prior := fstest.MapFS{}
	files, err := migrations.FS.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Name() >= "0023" {
			continue
		}
		data, err := migrations.FS.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		prior[file.Name()] = &fstest.MapFile{Data: data}
	}
	if _, err = db.migrateFrom(ctx, prior, MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	exec(t, db, `INSERT INTO namespaces(name) VALUES ('billing');
        INSERT INTO queues(ns,name) VALUES ('billing','ship'),('legacy','ship');
        INSERT INTO concurrency_groups(ns,key,max_running) VALUES ('billing','batch',3);
        INSERT INTO schedules(ns,id,spec,action) VALUES ('billing','weekly','{}','{}');
        INSERT INTO api_keys(id,ns,name,role,prefix,hash,created_at,last_used_at) VALUES
            (gen_random_uuid(),'billing','client','client','x','x','2020-01-01','2021-01-01'),
            (gen_random_uuid(),'*','root','admin','y','y','2020-01-01',NULL);
        INSERT INTO bulk_operations(id,ns,action,status,total,rate,max_runs,request_id)
            VALUES(gen_random_uuid(),'billing','cancel','PENDING',0,1,10,'req');
        INSERT INTO schedule_backfills(id,ns,schedule_id,start_at,end_at,max_concurrent,status,total,request_id)
            VALUES(gen_random_uuid(),'billing','weekly',now(),now(),1,'RUNNING',1,'req');
        INSERT INTO namespace_storage(ns,measured_at,open_runs,closed_runs,active_bytes,retained_bytes,events)
            VALUES ('billing',now(),1,2,3,4,5);
        INSERT INTO usage_daily(ns,day,metric,value) VALUES ('billing',current_date,'count',7),('unknown',current_date,'count',1);
        INSERT INTO runs(run_id,ns,workflow_id,workflow_type,queue,status,request_id)
            VALUES(gen_random_uuid(),'billing','w','Order','ship','RUNNING','request')`)
	if _, err = db.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "unowned usage_daily") {
		t.Fatalf("unowned usage: %v", err)
	}
	check := func(q string) {
		t.Helper()
		var ok bool
		if err := db.Pool.QueryRow(ctx, "SELECT "+q).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s: got %t, %v", q, ok, err)
		}
	}
	check(`NOT EXISTS(SELECT FROM namespaces WHERE name='unknown') AND (SELECT sum(value) FROM usage_daily)=8`)
	exec(t, db, "INSERT INTO namespaces(name) VALUES ('unknown')")
	if _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if again, err := db.Migrate(ctx); err != nil || len(again) > 0 {
		t.Fatalf("repeat: %v %v", again, err)
	}
	for _, tbl := range []string{"queues", "concurrency_groups", "api_keys", "bulk_operations", "schedule_backfills", "schedules", "usage_daily", "namespace_storage"} {
		check("(SELECT count(*) FROM " + tbl + " t JOIN namespaces n ON n.id=t.namespace_id AND n.name=t.ns WHERE n.name='billing')=1")
	}
	check(`(SELECT namespace_id IS NULL FROM api_keys WHERE ns='*') AND NOT EXISTS(SELECT FROM namespaces WHERE name='*')`)
	check(`(SELECT updated_at=last_used_at FROM api_keys WHERE ns='billing')`)
	check(`(SELECT created_at IS NULL FROM queues WHERE ns='legacy')`)
	check(`EXISTS(SELECT FROM workflow_request_receipts w JOIN runs r USING(run_id) WHERE w.request_key=sutra_workflow_request_key('start','billing','w','request'))`)
	check(`(SELECT count(*) FROM pg_constraint WHERE conrelid='namespaces'::regclass AND contype='p' AND pg_get_constraintdef(oid)='PRIMARY KEY (id)')=1`)
	for _, tc := range []struct{ sql, code string }{
		{"INSERT INTO namespaces(name) VALUES ('billing')", "23505"},
		{"UPDATE namespaces SET name='other' WHERE name='billing'", "23514"},
		{"UPDATE namespaces SET id=DEFAULT WHERE name='billing'", "23514"},
		{"UPDATE queues SET namespace_id=(SELECT id FROM namespaces WHERE name='default') WHERE ns='billing'", "23503"},
		{"UPDATE api_keys SET namespace_id=(SELECT id FROM namespaces WHERE name='billing') WHERE ns='*'", "23514"},
	} {
		_, err := db.Pool.Exec(ctx, tc.sql)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != tc.code {
			t.Fatalf("%s: %v", tc.sql, err)
		}
	}
	exec(t, db, `INSERT INTO queues(ns,name) VALUES ('billing','new');
        INSERT INTO usage_daily(ns,day,metric,value) VALUES ('billing',current_date,'count',3)
        ON CONFLICT(ns,day,metric) DO UPDATE SET value=usage_daily.value+excluded.value;
        INSERT INTO usage_daily(ns,day,metric,value) VALUES ('missing',current_date,'count',1)`)
	check(`(SELECT value=10 FROM usage_daily WHERE ns='billing')`)
	check(`NOT EXISTS(SELECT FROM namespaces WHERE name='missing')`)
	check(`(SELECT created_at IS NOT NULL FROM queues WHERE name='new')`)
	for _, tc := range []struct{ table, set, filter string }{
		{"queues", "paused=true", "name='new'"},
		{"concurrency_groups", "max_running=5", "ns='billing'"},
		{"api_keys", "revoked_at=now()", "ns='billing'"},
		{"bulk_operations", "total=1", "ns='billing'"},
		{"schedule_backfills", "started=1", "ns='billing'"},
		{"schedules", "paused=true", "ns='billing'"},
		{"namespaces", "deletion_error='failed'", "name='billing'"},
	} {
		var before, after time.Time
		if err := db.Pool.QueryRow(ctx, "SELECT updated_at FROM "+tc.table+" WHERE "+tc.filter).Scan(&before); err != nil {
			t.Fatal(err)
		}
		if err := db.Pool.QueryRow(ctx, "UPDATE "+tc.table+" SET "+tc.set+" WHERE "+tc.filter+" RETURNING updated_at").Scan(&after); err != nil || !after.After(before) {
			t.Fatalf("%s: %v -> %v, %v", tc.table, before, after, err)
		}
	}
	exec(t, db, `UPDATE queues SET tokens=0.5 WHERE ns='billing' AND name='ship'`)
	check(`(SELECT updated_at < (SELECT updated_at FROM queues WHERE name='new') FROM queues WHERE name='ship' AND ns='billing')`)
}

// Multiple replicas may configure a queue before a namespace's first start.
// Old and new writers must see the same identity and aggregate a single counter.
func TestConcurrentNamespaceBindingDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "mixed-" + uuid.NewString()
	const workers = 12
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			_, err := db.Pool.Exec(ctx, `INSERT INTO queues(ns,name) VALUES ($1,'same')
                ON CONFLICT(ns,name) DO UPDATE SET paused=false`, ns)
			if err == nil {
				if i%2 == 0 {
					_, err = db.Pool.Exec(ctx, `INSERT INTO usage_daily(ns,day,metric,value)
                        VALUES($1,(now() AT TIME ZONE 'UTC')::date,'mixed',1)
                        ON CONFLICT(ns,day,metric) DO UPDATE SET value=usage_daily.value+1`, ns)
				} else {
					db.Usage.Add(ns, "mixed", 1)
					_, err = db.FlushUsage(ctx)
				}
			}
			results <- err
		}(i)
	}
	for range workers {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	var count, total int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*),coalesce(sum(u.value),0)
        FROM namespaces n JOIN queues q ON q.namespace_id=n.id
        JOIN usage_daily u ON u.namespace_id=n.id WHERE n.name=$1`, ns).Scan(&count, &total); err != nil || count != 1 || total != workers {
		t.Fatalf("rows %d, total %d: %v", count, total, err)
	}
	missing := "missing-" + ns
	db.Usage.Add(missing, "ignored", 1)
	if _, err := db.FlushUsage(ctx); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := db.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM namespaces WHERE name=$1)", missing).Scan(&exists); err != nil || exists {
		t.Fatalf("usage created a namespace: %v, %v", exists, err)
	}
}
