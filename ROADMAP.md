# Roadmap

These priorities guide discussion. They carry no promised delivery dates.

## Public beta

- Rehearse upgrades from earlier schemas with open workflows. Keep replay histories and cancellation cases as regression fixtures.
- Publish comparable latency, throughput and memory measurements with the hardware, workflow depth and worker configuration.
- Exercise the Helm chart against disposable clusters, including a rolling restart, unavailable database and secret rotation.
- Measure database growth and recovery time for installations that keep every payload in PostgreSQL.

## Before a stable release

- Define the supported PostgreSQL and Go version matrix and the compatibility window for mixed worker versions.
- Document migration and deprecation procedures with tested rollback boundaries.
- Test promotion of a PostgreSQL standby under load. Check for lost or stuck runs and publish the measured failover time.
- Validate backup recovery under sustained load, including external effects and long-lived timers.

## Under consideration

Portable object storage adapters and additional worker languages need concrete use cases and a compatibility plan. The default installation should remain a server and PostgreSQL.

[Propose a change](https://github.com/debrajrout/sutra/issues/new/choose) · [Shipped changes](docs/CHANGELOG.md)
