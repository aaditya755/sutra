# Payload zstd compression: test results (2026-12-15)

Branch `feat/payload-zstd`, from main `38f43a6`. Docker stack: 2 servers, Postgres 17, fake GCS.

| Test | Result |
|---|---|
| Unit: codec (round trips, damaged data, size limit, concurrent use, `-race`) | pass |
| Unit: payload store (off stores raw, on round trips, reads work with either setting, all-or-nothing PutAll, limit on raw size, damaged value is an error) | pass |
| Config: `SUTRA_PAYLOAD_COMPRESSION` (default off, bad values stop the server) | pass |
| Real DB: compressed values in every payload column (no `payload_refs` rows, not seen as GCS data, heartbeat preview decoded) | pass; fails with the old heartbeat SQL (mutation check) |
| Full `go test -race ./internal/...` + SDK | pass |
| Docker e2e, compression on for every test | 121 pass, 6 skip, 1 fail (TestPZ1/inline: test bug, its data went over the 1 KB inline limit after JSON escaping); fixed, TestPZ1 re-run: pass |
| TestPZ1 inline: 604-byte input stored in 164 bytes; GCS objects stored compressed; describe, history, export and `input_bytes` show the real payload | pass |
| Rolling deploy under load (L1, 8,000 workflows per step): old code → new (off) → new (zstd, one server at a time) → new (off) | 3 × 8,000 completed, 0 lost, 0 stuck, 0 re-runs; 270 / 272 / 239 workflows/s |
| Rollback: rows written with compression on, then both servers switched to off, then read back | intact |

Not measured: an on/off load-speed and table-size comparison. The load tool's payloads are under 256 bytes, so nothing gets compressed there. Size gains come from the separate benchmark (see concepts/payloads-and-gcs.md#compression).
