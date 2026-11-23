//go:build e2e

package e2e

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/debrajrout/sutra/internal/store"
)

// Hold the run lock so the background reaper cannot rotate the test token.
func TestExpiredLeaseBeforeReaper(t *testing.T) {
	for _, kind := range []string{"workflow", "activity"} {
		t.Run(kind, func(t *testing.T) {
			queue := uniq(t)
			run := start(t, queue, queue, "ThreeStep", nil)
			if kind == "activity" {
				if _, err := db.Exec(bg, `INSERT INTO steps (run_id,seq,kind,name,status) VALUES ($1,0,'activity','test','STARTED')`, run.RunID); err != nil {
					t.Fatal(err)
				}
			}
			guard, err := db.Begin(bg)
			if err != nil {
				t.Fatal(err)
			}
			defer guard.Rollback(bg)
			if _, err := guard.Exec(bg, "SELECT run_id FROM runs WHERE run_id=$1 FOR UPDATE", run.RunID); err != nil {
				t.Fatal(err)
			}
			token := uuid.New()
			var id int64
			err = db.QueryRow(bg, `UPDATE tasks SET kind=$2, lease_token=$3, lease_expires_at=clock_timestamp()-interval '1 second'
                  WHERE run_id=$1 RETURNING id`, run.RunID, kind, token).Scan(&id)
			if err != nil {
				t.Fatal(err)
			}
			storage := &store.DB{Pool: db}
			err = storage.InTx(bg, func(tx *store.Tx) error {
				_, err := tx.LockLeasedTask(bg, "default", id, token)
				return err
			})
			if !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("completion fence: got %v", err)
			}
			if kind == "workflow" {
				err = storage.HeartbeatWorkflowTask(bg, "default", id, token, time.Minute)
			} else {
				_, err = storage.Heartbeat(bg, "default", id, token, nil)
			}
			if !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("heartbeat: got %v", err)
			}
			if err = storage.ReleaseTask(bg, "default", id, token); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("release: got %v", err)
			}
			if _, err = guard.Exec(bg, "DELETE FROM runs WHERE run_id=$1", run.RunID); err != nil {
				t.Fatal(err)
			}
			if err = guard.Commit(bg); err != nil {
				t.Fatal(err)
			}
		})
	}
}
