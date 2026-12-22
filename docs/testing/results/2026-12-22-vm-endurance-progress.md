# VM endurance progress snapshot

This is an in-progress snapshot from the independent VM run. It is not the
final endurance audit.

**Captured:** 2026-12-22 04:45 UTC  
**VM:** `other service` in `a single region`  
**Project:** `example-project`  
**Build:** `sutra-ha-revised:trial`  
**Target:** 1,728,000 workflows

## Workflow counters

| Counter | Value |
|---|---:|
| Completed workflows | 1,097,907 |
| Running workflows | 7 |
| Total workflows created | 1,097,914 |
| Completed activities | 3,293,742 |
| Activity attempts above the first attempt | 7 |
| Maximum activity attempt | 2 |
| Remaining workflows | 630,086 |

No workflow rows were in another state when sampled.

## Infrastructure

- VM status was `RUNNING`.
- All Sutra containers were healthy.
- The 60 GB endurance disk at `/mnt/sutra-ha` had 37 GB free.
- The 20 GB root disk had 4.6 GB free.
- The endurance stack had been running for about 30 hours.

At the observed rate, the remaining work was estimated at roughly 17–18 hours.
The estimate can change with retries, restarts, or database pacing.

## Final-audit requirements

Keep this snapshot separate from the final result. The final audit still needs
the complete receipt and activity comparison, mismatch count, retry count,
queue-age timeline, database wait samples, and the final disk and memory
measurements.
