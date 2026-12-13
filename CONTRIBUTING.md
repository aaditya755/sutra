# Contributing

Read the [code of conduct](CODE_OF_CONDUCT.md). Discuss API or schema changes in an issue first. Fork, branch and include the failure case, implementation, docs and a changelog entry in your PR. Use synthetic histories and remove secrets. Contributions use the repository Apache-2.0 license.

Use Go 1.26 and Docker Compose v2 on Linux for the failure suite. Run make test, then make e2e on an isolated local stack (it interrupts containers), then go run ./test/load -scenario L1 -n 500. Save sanitized results under docs/testing/results. For replay changes run the benchmark command in .github/workflows/ci.yml with the same Go version, CPU and machine before and after. Report allocations, timings and variance. Add numbered migrations and test upgrades from older data. Preserve lease fencing and request idempotency.
