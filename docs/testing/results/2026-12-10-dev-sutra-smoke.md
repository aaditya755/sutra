# Development Sutra smoke · 2026-12-10

## Result

Pass for the checked development paths.

- `https://sutra.example.com returned HTTP 200.
- Public `whoami` without a key returned 401. Authenticated `whoami`, test-namespace stats, and API keys returned 200.
- The browser showed 1 active and 5 revoked API-key records. Revoked records were hidden by default, revealed by keyboard toggle, and hidden again by click.
- The served index asset list matched the local console build for `531a177`.

## Workflow canary

The isolated test-namespace workflow `dev-lease-canary-1796902876112980000` finished in 38.187s. With artificial 2s staging and 35s final-save delays, 131072 bytes round-tripped with exactly 1 GCS reference, 1 staging request, and 1 save.

## Deployment and database

Both deployment pods were ready on image revision `531a177`. Each exposed primary max 40, namespace-lock max 8, and GCS cleanup off. The HPA max was 3. A 25% rolling surge rounds to 1 extra pod, giving 144 steady connections and 192 during rollout.

Cloud SQL reported `max_connections=800`, `reserved=0`, `superuser_reserved=3`, and 32 client sessions at the sample. The GCS bucket had seven-day soft delete. Cloud SQL had the STANDARD backup tier selected. Automated backups and point-in-time recovery were disabled, and the backup list was empty.

## Bounded development load

Queue `dev-bounded-load-1796903685649216000` ran with at most 8 in flight and 8 starts per second.

| Workload | Result | p50 | p95 | p99 | Wall |
|---|---|---:|---:|---:|---:|
| 240 short workflows with an activity | 240/240 exact matches | 313ms | 388ms | 2.09s | 31.352s |
| 48 staged 128-KiB+ results | 48/48 exact matches | 476ms | 917ms | 996ms | 6.394s |

The staged run had 48 staging requests, 48 real GCS references, and 48 accepted saves. Namespace open count was 0 before and after.

## Limits

Cloud SQL rejected the approved attempt to enable seven retained backups and seven days of transaction logs. HTTP 400 reported `The following Operation(s) are not allowed for Cloud SQL Free Trial Instance: [Pitr, Backup Configuration]`. A follow-up check confirmed that both settings stayed off and the instance was `RUNNABLE`. The restore drill remains blocked.

The read-only `sutra verify-payloads -ns test -concurrency 4 -json` job checked 49 references from the live database against 49 GCS objects. It found zero missing objects and zero errors in 3.327s.
