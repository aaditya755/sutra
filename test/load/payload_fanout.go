package main

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

// L18: one workflow task schedules 1,000 and then 5,000 activities whose inputs are
// over the inline limit, so every input (and every output) is a GCS reference that
// the payload_refs triggers (migration 0016) register. Checks that a big fan-out
// commits, that every reference is registered, and how many locks the commit holds
// (advisory locks come out of the server-wide lock table, which is
// max_locks_per_transaction x max_connections slots shared by every transaction).
// fanoutPad: just over the e2e inline limit (SUTRA_PAYLOAD_INLINE_MAX=1024), so every
// input is a GCS reference while 5,000 inputs still fit in one task completion
// request (limited to SUTRA_PAYLOAD_MAX + 64 KiB = about 10 MiB).
const fanoutPad = 1100

func l18(ctx context.Context) bool {
	ok := true
	for _, per := range []int{1000, 5000} {
		q := fmt.Sprintf("load-l18-%d-%d", per, time.Now().Unix())
		ws := startWorkers(q, *workers)
		var peakAdvisory, peakAll atomic.Int64
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() { // sample the lock table while the fan-out runs
			defer close(done)
			for {
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
				var adv, all int64
				if db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE locktype = 'advisory'), count(*) FROM pg_locks`).Scan(&adv, &all) == nil {
					if adv > peakAdvisory.Load() {
						peakAdvisory.Store(adv)
					}
					if all > peakAll.Load() {
						peakAll.Store(all)
					}
				}
			}
		}()
		t0 := time.Now()
		wid := q + "-wf"
		_, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: wid, Queue: q}, "FanOutWF", map[string]int{"count": per, "pad": fanoutPad})
		if err != nil {
			fmt.Println("L18 start:", err)
		}
		pass := waitDone(ctx, wid, 1, 15*time.Minute)
		took := time.Since(t0)
		close(stop)
		<-done
		stopAll(ws)
		var status string
		var commitS float64
		var refs, stepRefs int64
		must(db.QueryRow(ctx, `SELECT status FROM runs WHERE workflow_id = $1`, wid).Scan(&status))
		must(db.QueryRow(ctx, `SELECT coalesce(max(extract(epoch FROM e.at - (e.details->>'started_at')::timestamptz)), 0)
			FROM run_events e JOIN runs r USING (run_id) WHERE r.workflow_id = $1 AND e.type = 'WorkflowTaskCompleted'
			AND (e.details->>'commands')::int >= $2`, wid, per).Scan(&commitS))
		// Every step input and output must be registered: refs held by rows = refs in payload_refs.
		must(db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE substring(s.input FOR 11) = '\x0073757472612d7265663a'::bytea)
				+ count(*) FILTER (WHERE substring(s.output FOR 11) = '\x0073757472612d7265663a'::bytea),
			(SELECT count(*) FROM payload_refs pr WHERE pr.src IN (4, 5) AND split_part(pr.key, '/', 1) = (SELECT run_id::text FROM runs WHERE workflow_id = $1))
			FROM steps s JOIN runs r USING (run_id) WHERE r.workflow_id = $1`, wid).Scan(&stepRefs, &refs))
		good := err == nil && pass && status == "COMPLETED" && stepRefs == int64(2*per) && refs == stepRefs
		ok = ok && good
		fmt.Fprintf(&report, "### L18 fan-out of %d activities with %d-byte inputs (GCS references) in one workflow task — %s\n\n", per, fanoutPad+len("item-0"),
			map[bool]string{true: "PASS", false: "FAIL"}[good])
		fmt.Fprintf(&report, "- run %s in %.1fs; fan-out task start → commit %.2fs; references in steps %d (want %d), registered in payload_refs %d\n",
			status, took.Seconds(), commitS, stepRefs, 2*per, refs)
		fmt.Fprintf(&report, "- peak locks held in the whole database while it ran: advisory %d, all %d\n\n", peakAdvisory.Load(), peakAll.Load())
	}
	return ok
}
