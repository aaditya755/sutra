# Sutra v0.1.0-beta.2 on Docker Desktop

Interrupted · InterruptedError · 2026-12-14T03:38:22+05:30

Local measurements on a Ryzen 5 5600H, 12 logical CPUs, 16 GB host RAM, Docker limited to 5.79 GiB. One release server and PostgreSQL, synchronous commit on. See [methodology](../../README.md).

| Phase | Workers | Driver exit | Completed | Open | Other | p50 s | p95 s | p99 s | p99.9 s | DB MiB | WAL MiB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| pilot | 4 | 0 | 6750.0 | 0.0 | 0.0 | 0.082 | 3.462 | 3.546 | 3.585 | 54.0 | 150.0 |
| burst1 | 2 | 0 | 2000.0 | 0.0 | 0.0 | 18.307 | 20.655 | 20.733 | 20.743 | 26.0 | 42.0 |
| burst2 | 4 | 0 | 2000.0 | 0.0 | 0.0 | 8.475 | 11.3 | 11.381 | 11.408 | 43.0 | 43.0 |
| burst3 | 8 | 0 | 2000.0 | 0.0 | 0.0 | 4.798 | 5.762 | 5.839 | 5.866 | 54.0 | 46.0 |
| burst4 | 8 | 0 | 2000.0 | 0.0 | 0.0 | 4.996 | 5.269 | 5.349 | 5.361 | 66.0 | 46.0 |
| burst5 | 4 | 0 | 2000.0 | 0.0 | 0.0 | 8.574 | 11.095 | 11.191 | 11.21 | 80.0 | 43.0 |
| burst6 | 2 | 0 | 2000.0 | 0.0 | 0.0 | 17.721 | 19.681 | 19.751 | 19.818 | 90.0 | 40.0 |
| restart-server | 4 | 0 | 4000.0 | 0.0 | 0.0 | 33.673 | 37.301 | 58.997 | 60.437 | 41.0 | 88.0 |
| restart-postgres | 4 | 0 | 4000.0 | 0.0 | 0.0 | 14.561 | 20.021 | 45.089 | 73.102 | 44.0 | 91.0 |
| sleep10000 | 8 | 1 | 4000.0 | 10000.0 | 0.0 | 3.265 | 3.762 | 3.828 | 3.857 | 66.0 | 141.0 |
| sleep50000 | 8 | 1 | 4000.0 | 50000.0 | 0.0 | 3.218 | 3.325 | 4.076 | 4.111 | 172.0 | 391.0 |
| sleep100000 | 8 | 1 | 4000.0 | 100000.0 | 0.0 | 3.217 | 4.11 | 4.358 | 4.393 | 304.0 | 713.0 |
| soak01 | 4 | 0 | 43200.0 | 0.0 | 0.0 | 0.116 | 0.139 | 0.827 | 2.966 | 263.0 | 1014.0 |
| soak02 | 4 | 0 | 43200.0 | 0.0 | 0.0 | 0.102 | 0.12 | 0.145 | 1.468 | 512.0 | 1195.0 |

## Paced tests

| Phase | Target/s | Accepted | Start errors | Completed/s (second half) | Backlog | Drain s | p99 s | Within limits |
|---|---:|---:|---:|---:|---:|---:|---:|---|
| pilot | 10 | 450 | 0 | 9.997 | 1 | 1.003 | 0.085 | True |
| pilot | 20 | 900 | 0 | 19.995 | 2 | 1.002 | 0.077 | True |
| pilot | 30 | 1350 | 0 | 30.035 | 2 | 1.001 | 0.086 | True |
| pilot | 40 | 1800 | 0 | 32.264 | 85 | 2.003 | 3.071 | False |
| pilot | 50 | 2250 | 0 | 33.621 | 106 | 2.004 | 3.571 | False |
| soak01 | 24 | 43200 | 0 | 24.001 | 3 | 1.003 | 0.827 | True |
| soak02 | 24 | 43200 | 0 | 24.0 | 3 | 1.004 | 0.145 | True |

## Sampled resource use

CPU is the sum across server, database and driver (100% = one logical core). Memory is the maximum sum of simultaneous Docker samples. The pilot only has partial resource coverage.

| Phase | Samples | Mean CPU % | Peak MiB |
|---|---:|---:|---:|
| pilot | 2 | 228.4 | 366.4 |
| burst1 | 1 | 357.8 | 188.1 |
| burst2 | 1 | 75.0 | 244.5 |
| burst3 | 2 | 250.3 | 376.6 |
| burst4 | 2 | 256.9 | 390.4 |
| burst5 | 1 | 267.0 | 317.6 |
| burst6 | 1 | 370.5 | 318.0 |
| restart-server | 3 | 350.0 | 337.7 |
| restart-postgres | 3 | 286.4 | 324.1 |
| sleep10000 | 3 | 288.4 | 405.1 |
| sleep50000 | 11 | 240.7 | 559.4 |
| sleep100000 | 20 | 228.8 | 659.0 |
| soak01 | 56 | 177.1 | 553.3 |
| soak02 | 56 | 155.9 | 799.8 |

### Soak memory by sample

![Combined container memory](memory.svg)
