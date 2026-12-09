package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/debrajrout/sutra/sdk/api"
)

func ref(object string) []byte { return append([]byte("\x00sutra-ref:"), object...) }

func objName(ns string) string {
	return fmt.Sprintf("payloads/%s/%s/%s", ns, time.Now().UTC().Format("2006-01-02"), uuid.NewString())
}

// refsOf returns the registered objects of a key prefix, sorted.
func refsOf(t *testing.T, db *DB, keyPrefix string) []string {
	t.Helper()
	rows, err := db.Pool.Query(context.Background(), `SELECT src || ':' || object FROM payload_refs WHERE key LIKE $1 || '%' ORDER BY 1`, keyPrefix)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s) //nolint:errcheck
		out = append(out, s)
	}
	rows.Close()
	sort.Strings(out)
	return out
}

func exec(t *testing.T, db *DB, sql string, args ...any) {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// The registry follows every payload column through insert, update and delete,
// including rows removed by the runs ON DELETE CASCADE, and ignores inline values.
func TestPayloadRefRegistryDB(t *testing.T) {
	db := openTestDB(t, "store")
	ns := "refs-" + uuid.NewString()[:8]
	o := map[string]string{}
	for _, k := range []string{"in", "res", "state", "sin", "sout", "hb", "sig", "bulk", "in2"} {
		o[k] = objName(ns)
	}
	run := uuid.New()
	exec(t, db, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, input) VALUES ($1, $2, 'w', 'T', 'q', 'RUNNING', $3)`, run, ns, ref(o["in"]))
	exec(t, db, `UPDATE runs SET result = $2, state = $3 WHERE run_id = $1`, run, ref(o["res"]), ref(o["state"]))
	exec(t, db, `INSERT INTO steps (run_id, seq, kind, name, status, input) VALUES ($1, 1, 'activity', 'a', 'SCHEDULED', $2)`, run, ref(o["sin"]))
	exec(t, db, `UPDATE steps SET output = $2, heartbeat = $3 WHERE run_id = $1 AND seq = 1`, run, ref(o["sout"]), ref(o["hb"]))
	exec(t, db, `INSERT INTO steps (run_id, seq, kind, name, status, input) VALUES ($1, 2, 'activity', 'b', 'SCHEDULED', '"inline"')`, run)
	exec(t, db, `INSERT INTO signals (run_id, name, payload) VALUES ($1, 's', $2)`, run, ref(o["sig"]))
	want := []string{"1:" + o["in"], "2:" + o["res"], "3:" + o["state"], "4:" + o["sin"], "5:" + o["sout"], "6:" + o["hb"]}
	got := append(refsOf(t, db, run.String()), "")
	got = got[:len(got)-1]
	var sig []string
	for _, s := range refsOf(t, db, "") {
		if s == "7:"+o["sig"] {
			sig = append(sig, s)
		}
	}
	sort.Strings(want)
	if fmt.Sprint(got) != fmt.Sprint(want) || len(sig) != 1 {
		t.Fatalf("registry after writes:\n got %v\nwant %v (signal %v)", got, want, sig)
	}
	// Replace a reference with another, and one with an inline value.
	exec(t, db, `UPDATE runs SET input = $2, state = '"small"' WHERE run_id = $1`, run, ref(o["in2"]))
	got = refsOf(t, db, run.String())
	for _, s := range got {
		if s == "1:"+o["in"] || s == "3:"+o["state"] {
			t.Fatalf("old reference still registered: %v", got)
		}
	}
	// Bulk operation payload.
	bulk := uuid.New()
	exec(t, db, `INSERT INTO bulk_operations (id, ns, action, signal_name, signal_payload, status, total, rate, max_runs, request_id)
		VALUES ($1, $2, 'signal', 's', $3, 'PENDING', 0, 10, 10, 'req')`, bulk, ns, ref(o["bulk"]))
	if refs := refsOf(t, db, bulk.String()); len(refs) != 1 {
		t.Fatalf("bulk ref: %v", refs)
	}
	exec(t, db, `DELETE FROM bulk_operations WHERE id = $1`, bulk)
	// Deleting the run removes its steps and signals (cascade): every reference goes.
	exec(t, db, `DELETE FROM runs WHERE run_id = $1`, run)
	var left int
	if err := db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM payload_refs WHERE object LIKE 'payloads/' || $1 || '/%'`, ns).Scan(&left); err != nil || left != 0 {
		t.Fatalf("references left after delete: %d %v", left, err)
	}
}

// Rows written before migration 0016 (triggers skipped here with
// session_replication_role = replica) are registered by the backfill.
func TestPayloadRefBackfillDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "backfill-" + uuid.NewString()[:8]
	var objects []string
	err := db.InTx(ctx, func(tx *Tx) error {
		if _, err := tx.tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
			return err
		}
		for i := 0; i < 30; i++ {
			run, oi, os, og := uuid.New(), objName(ns), objName(ns), objName(ns)
			objects = append(objects, oi, os, og)
			if _, err := tx.tx.Exec(ctx, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, input) VALUES ($1, $2, $3, 'T', 'q', 'COMPLETED', $4)`,
				run, ns, fmt.Sprint("w", i), ref(oi)); err != nil {
				return err
			}
			if _, err := tx.tx.Exec(ctx, `INSERT INTO steps (run_id, seq, kind, name, status, output) VALUES ($1, 1, 'activity', 'a', 'COMPLETED', $2)`, run, ref(os)); err != nil {
				return err
			}
			if _, err := tx.tx.Exec(ctx, `INSERT INTO signals (run_id, name, payload) VALUES ($1, 's', $2)`, run, ref(og)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	refd, _ := db.ReferencedPayloads(ctx, objects)
	if len(refd) != 0 {
		t.Fatalf("triggers were skipped, want 0 registered, got %d", len(refd))
	}
	exec(t, db, `UPDATE payload_gc_state SET backfill_table = 'runs', backfill_cursor = '', backfill_done_at = NULL`)
	pages := 0
	for {
		_, _, done, err := db.BackfillPayloadRefs(ctx, 7) // small pages: many cursor steps
		if err != nil {
			t.Fatal(err)
		}
		pages++
		if done {
			break
		}
		if pages > 10000 {
			t.Fatal("backfill does not finish")
		}
	}
	refd, _ = db.ReferencedPayloads(ctx, objects)
	if len(refd) != len(objects) {
		t.Fatalf("backfill registered %d of %d references", len(refd), len(objects))
	}
	st, _ := db.PayloadGCState(ctx)
	if st.BackfillTable != "" || st.BackfillDoneAt == nil {
		t.Fatalf("state after backfill: %+v", st)
	}
	// Running it again is a no-op.
	if _, _, done, err := db.BackfillPayloadRefs(ctx, 7); !done || err != nil {
		t.Fatalf("second backfill: %v %v", done, err)
	}
}

func isFence(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "SU001"
}

// markConfirmed marks objects as orphans and confirms them (barrier + confirm), as a
// scan pass does.
func markConfirmed(t *testing.T, db *DB, created time.Time, objects ...string) {
	t.Helper()
	ctx := context.Background()
	for _, o := range objects {
		if _, err := db.MarkPayloadOrphan(ctx, PayloadObject{Name: o, Generation: 1, Size: 10, Created: created}); err != nil {
			t.Fatalf("mark %s: %v", o, err)
		}
	}
	before, err := db.PayloadBarrier(ctx, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.ConfirmPayloadOrphans(ctx, before); err != nil {
		t.Fatal(err)
	}
}

const testStaleFence = 15 * time.Minute

// The fence: once an orphan is claimed (about to be deleted), writing a reference to
// it fails; before the claim, writing one drops the orphan row (resets its clock).
func TestPayloadOrphanFenceDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "fence-" + uuid.NewString()[:8]
	old := time.Now().Add(-time.Hour)
	a, b := objName(ns), objName(ns)
	markConfirmed(t, db, old, a, b)
	// a gets a reference: its orphan row goes.
	run := uuid.New()
	exec(t, db, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, input) VALUES ($1, $2, 'w', 'T', 'q', 'RUNNING', $3)`, run, ns, ref(a))
	if _, err := db.ClaimPayloadOrphan(ctx, a, 0, testStaleFence); !errors.Is(err, ErrNotFound) {
		t.Fatalf("claim of a referenced object: want not found (row dropped by the trigger), got %v", err)
	}
	if made, _ := db.MarkPayloadOrphan(ctx, PayloadObject{Name: a, Generation: 1, Size: 10, Created: old}); made {
		t.Fatal("a referenced object must not be marked")
	}
	// b is claimed: a reference to it now fails, and keeps failing until the row is dropped.
	if _, err := db.ClaimPayloadOrphan(ctx, b, 0, testStaleFence); err != nil {
		t.Fatal(err)
	}
	_, err := db.Pool.Exec(ctx, `INSERT INTO signals (run_id, name, payload) VALUES ($1, 's', $2)`, run, ref(b))
	if !isFence(err) {
		t.Fatalf("reference to a claimed object: want SU001, got %v", err)
	}
	// A second claim of a fenced row is refused (deleting_at IS NULL check) until the
	// fence is stale.
	if _, err := db.ClaimPayloadOrphan(ctx, b, 0, testStaleFence); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second claim of a fenced row: want not found, got %v", err)
	}
	if due, _ := db.DuePayloadOrphans(ctx, 0, testStaleFence, 1000); containsOrphan(due, b) {
		t.Fatal("a freshly fenced row must not be listed as due")
	}
	exec(t, db, `UPDATE payload_orphans SET deleting_at = now() - interval '1 hour' WHERE object = $1`, b)
	if due, _ := db.DuePayloadOrphans(ctx, 0, testStaleFence, 1000); !containsOrphan(due, b) {
		t.Fatal("a stale fence (job stopped mid-delete) must be listed so the delete finishes")
	}
	if _, err := db.ClaimPayloadOrphan(ctx, b, 0, testStaleFence); err != nil {
		t.Fatalf("claim of a stale fence: %v", err)
	}
	// A claim whose grace has not passed is refused, and an unconfirmed candidate is never due.
	c, d := objName(ns), objName(ns)
	markConfirmed(t, db, old, c)
	if _, err := db.ClaimPayloadOrphan(ctx, c, time.Hour, testStaleFence); !errors.Is(err, ErrNotFound) {
		t.Fatalf("claim inside the grace period: %v", err)
	}
	if due, _ := db.DuePayloadOrphans(ctx, time.Hour, testStaleFence, 1000); containsOrphan(due, c) {
		t.Fatal("orphan inside its grace period listed as due")
	}
	db.MarkPayloadOrphan(ctx, PayloadObject{Name: d, Generation: 1, Size: 1, Created: old}) //nolint:errcheck
	if due, _ := db.DuePayloadOrphans(ctx, 0, testStaleFence, 1000); containsOrphan(due, d) {
		t.Fatal("an unconfirmed candidate listed as due")
	}
	if _, err := db.ClaimPayloadOrphan(ctx, d, 0, testStaleFence); !errors.Is(err, ErrNotFound) {
		t.Fatalf("claim of an unconfirmed candidate: %v", err)
	}
	for _, o := range []string{b, c, d} {
		if err := db.DropPayloadOrphan(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, db, `DELETE FROM runs WHERE run_id = $1`, run)
}

func containsOrphan(due []PayloadOrphan, object string) bool {
	for _, d := range due {
		if d.Object == object {
			return true
		}
	}
	return false
}

// The barrier: a reference written by a transaction that is still open when the job
// marks the object is invisible to the mark. The barrier must wait for that
// transaction, so the confirm sees the reference and drops the candidate.
// (Mutation check: confirming without the barrier makes this test fail.)
func TestPayloadBarrierWaitsForOpenWriterDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "barrier-" + uuid.NewString()[:8]
	run := uuid.New()
	exec(t, db, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status) VALUES ($1, $2, 'w', 'T', 'q', 'RUNNING')`, run, ns)
	o := objName(ns)
	writer, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback(ctx) //nolint:errcheck // a failed test must not leave the pool waiting on this connection
	if _, err := writer.Exec(ctx, `INSERT INTO signals (run_id, name, payload) VALUES ($1, 's', $2)`, run, ref(o)); err != nil {
		t.Fatal(err)
	}
	if made, err := db.MarkPayloadOrphan(ctx, PayloadObject{Name: o, Generation: 1, Size: 1, Created: time.Now().Add(-time.Hour)}); err != nil || !made {
		t.Fatalf("the uncommitted reference is invisible, so the mark makes a candidate: %v %v", made, err)
	}
	// The barrier times out while the writer is open.
	if _, err := db.PayloadBarrier(ctx, 300*time.Millisecond); !errors.Is(err, ErrBarrierTimeout) {
		t.Fatalf("barrier with an older open transaction: want timeout, got %v", err)
	}
	type res struct {
		at  time.Time
		err error
	}
	done := make(chan res, 1)
	go func() { at, err := db.PayloadBarrier(ctx, 10*time.Second); done <- res{at, err} }()
	select {
	case r := <-done:
		t.Fatalf("barrier passed while an older writer is open: %v", r.err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	confirmed, dropped, err := db.ConfirmPayloadOrphans(ctx, r.at)
	if err != nil {
		t.Fatal(err)
	}
	var orphan bool
	db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM payload_orphans WHERE object = $1)`, o).Scan(&orphan) //nolint:errcheck
	if orphan || dropped < 1 {
		t.Fatalf("candidate with a reference must be dropped (confirmed %d, dropped %d, row left %v)", confirmed, dropped, orphan)
	}
	exec(t, db, `DELETE FROM runs WHERE run_id = $1`, run)
}

// Races: a reference written at the same moment as a claim. Exactly one side wins:
// either the claim sees the reference (and keeps the object), or the reference write
// fails on the fence. Never both "claimed" and "reference committed".
func TestPayloadClaimRaceDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "race-" + uuid.NewString()[:8]
	run := uuid.New()
	exec(t, db, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status) VALUES ($1, $2, 'w', 'T', 'q', 'RUNNING')`, run, ns)
	old := time.Now().Add(-time.Hour)
	var claimedWins, refWins, bad atomic.Int64
	for i := 0; i < 300; i++ {
		o := objName(ns)
		markConfirmed(t, db, old, o)
		var claimErr, refErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, claimErr = db.ClaimPayloadOrphan(ctx, o, 0, testStaleFence) }()
		go func() {
			defer wg.Done()
			_, refErr = db.Pool.Exec(ctx, `INSERT INTO signals (run_id, name, payload) VALUES ($1, 's', $2)`, run, ref(o))
		}()
		wg.Wait()
		switch {
		case claimErr == nil && isFence(refErr):
			claimedWins.Add(1)
		case refErr == nil && (errors.Is(claimErr, ErrPayloadReferenced) || errors.Is(claimErr, ErrNotFound)):
			refWins.Add(1)
		default:
			bad.Add(1)
			t.Errorf("round %d: claim=%v ref=%v", i, claimErr, refErr)
		}
		db.DropPayloadOrphan(ctx, o) //nolint:errcheck
	}
	t.Logf("claim won %d, reference won %d, bad %d", claimedWins.Load(), refWins.Load(), bad.Load())
	if bad.Load() != 0 {
		t.Fatal("a claim and a reference both succeeded")
	}
	// Marking vs. a reference at the same moment: after the barrier and confirm, never a
	// confirmed orphan row while a reference exists.
	for i := 0; i < 300; i++ {
		o := objName(ns)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			db.MarkPayloadOrphan(ctx, PayloadObject{Name: o, Generation: 1, Size: 1, Created: old}) //nolint:errcheck
		}()
		go func() {
			defer wg.Done()
			db.Pool.Exec(ctx, `INSERT INTO signals (run_id, name, payload) VALUES ($1, 's', $2)`, run, ref(o)) //nolint:errcheck
		}()
		wg.Wait()
		before, err := db.PayloadBarrier(ctx, 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := db.ConfirmPayloadOrphans(ctx, before); err != nil {
			t.Fatal(err)
		}
		var confirmed, referenced bool
		db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM payload_orphans WHERE object = $1 AND unreferenced_since IS NOT NULL),
			EXISTS (SELECT 1 FROM payload_refs WHERE object = $1)`, o).Scan(&confirmed, &referenced) //nolint:errcheck
		if confirmed && referenced {
			t.Fatalf("round %d: confirmed orphan row while the object is referenced", i)
		}
	}
	exec(t, db, `DELETE FROM runs WHERE run_id = $1`, run)
	_ = api.StatusRunning
}

// Namespaces may hold any UTF-8. The registered object name must be byte-for-byte the
// name Go wrote (not escaped), through the trigger, the backfill and the verify scan,
// and a reference to such an object must keep it from being marked.
func TestPayloadRefNonASCIINamesDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	for _, ns := range []string{"été", `a\b`, "emoji-🚀-ns", "日本語", `quote'"%_`} {
		o := objName(ns)
		run := uuid.New()
		exec(t, db, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, input) VALUES ($1, $2, 'w', 'T', 'q', 'RUNNING', $3)`, run, ns, ref(o))
		var got string
		if err := db.Pool.QueryRow(ctx, `SELECT object FROM payload_refs WHERE src = 1 AND key = $1`, run.String()).Scan(&got); err != nil {
			t.Fatalf("%s: %v", ns, err)
		}
		if got != o {
			t.Fatalf("trigger registered %q, Go wrote %q", got, o)
		}
		refd, err := db.ReferencedPayloads(ctx, []string{o})
		if err != nil || !refd[o] {
			t.Fatalf("%s: object not seen as referenced: %v %v", ns, refd, err)
		}
		if made, _ := db.MarkPayloadOrphan(ctx, PayloadObject{Name: o, Generation: 1, Size: 1, Created: time.Now().Add(-time.Hour)}); made {
			t.Fatalf("%s: a referenced object was marked orphan", ns)
		}
		// The verify scan reads names the same way.
		refs, _, err := db.ScanPayloadRefs(ctx, ns, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(refs) != 1 || refs[0].Object != o {
			t.Fatalf("%s: verify scan read %+v, want %q", ns, refs, o)
		}
		// The backfill reads names the same way: drop the registry row and rebuild it.
		exec(t, db, `DELETE FROM payload_refs WHERE key = $1`, run.String())
		exec(t, db, `UPDATE payload_gc_state SET backfill_table = 'runs', backfill_cursor = '', backfill_done_at = NULL WHERE id = 1`)
		for {
			_, _, done, err := db.BackfillPayloadRefs(ctx, 1000)
			if err != nil {
				t.Fatal(err)
			}
			if done {
				break
			}
		}
		if err := db.Pool.QueryRow(ctx, `SELECT object FROM payload_refs WHERE src = 1 AND key = $1`, run.String()).Scan(&got); err != nil || got != o {
			t.Fatalf("%s: backfill registered %q (%v), want %q", ns, got, err, o)
		}
		exec(t, db, `DELETE FROM runs WHERE run_id = $1`, run)
	}
}
