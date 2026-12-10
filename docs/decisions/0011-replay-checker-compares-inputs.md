# 0011: The replay checker compares step inputs

**Status:** accepted · 2026-12-10

## Context

The replay test (see [Replay testing](../guides/replay-testing.md)) checked only the kind and name of each step. A code change that altered an input passed the test. Live workers never check inputs either, so nothing caught the change before deploy.

## Decision

- The `Replayer` compares each activity and child workflow input with the input in the history. This is on by default. `ReplayerOptions{IgnoreInputs: true}` turns it off.
- A mismatch has its own error kind, `ReplayInputMismatch` (`input_mismatch`), and names the field, for example `$.amount: history 100, code 200`.
- Inputs are compared as JSON values, not as bytes. Key order, spaces, HTML escaping, and number spelling do not count. Numbers are compared exactly.
- Exports include step inputs. GCS payloads are read during the export, so the replayer compares real values. `?inputs=false` leaves them out.
- Live workers are unchanged. They are `BLOCKED` only when a step's kind or name differs.

## Alternatives rejected

- **Check inputs in live workers.** A harmless input change would block real runs, which is worse than a test failure in CI.
- **Compare the raw bytes.** Key order, spaces, or escaping would cause false failures, so the test would be noisy.

## Why

- The check runs in CI, before a change reaches production.
- Comparing values, not bytes, keeps the test about meaning.
- The default is on, because the test is the only place this kind of change is caught.

## See also

- [Replay testing: inputs](../guides/replay-testing.md#inputs)
- [Decision 0003: step journal replay](0003-step-journal-replay.md)
- [Versioning and BLOCKED runs](../concepts/versioning-and-blocked.md)
