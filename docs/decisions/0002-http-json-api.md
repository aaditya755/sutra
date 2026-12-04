# 0002: Plain HTTP/JSON API (not gRPC)

**Status:** accepted · 2026-11-17

## Context
The architecture draft said "Connect RPC (gRPC + HTTP/JSON)". That needs protobuf files, a code generator (buf) and generated code in the repo.

## Decision
Use a **plain HTTP/JSON API** (`/api/v1/...`) built on Go's standard `net/http`. Long polling is a normal HTTP request that waits up to 60s.

## Why
- Simpler: no code generation, no extra tools. Easy to read and debug with `curl`.
- Any language can call it without an SDK.
- Our load (thousands of calls per second at most) doesn't need gRPC's speed.

## Consequences
- The Go SDK has hand-written request/response types (shared in `sdk/` so server and SDK use the same structs).
- If we need gRPC later, we can add it next to HTTP; the engine underneath doesn't change.
