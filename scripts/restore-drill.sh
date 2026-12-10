#!/usr/bin/env bash
# Restore drill: run after a Postgres point-in-time restore, before the server takes
# traffic. It checks that every payload reference in the restored database still has
# its object in the bucket (docs/guides/restore-runbook.md#restore-drill).
#
#   SUTRA_DATABASE_URL=... SUTRA_GCS_BUCKET=... scripts/restore-drill.sh [-ns NAME] [-out FILE]
#
# Optional:
#   SUTRA_BIN      the sutra binary (default: "sutra" on PATH, else "go run ./cmd/sutra")
#   METRICS_URL    a server's /metrics; the drill refuses to run if payload cleanup is "on"
#                  there (turn it off first: runbook step 1)
#
# Exit codes: 0 = every reference resolves; 1 = some objects are missing (the JSON report
# lists them by run); 2 = the drill could not run.
set -euo pipefail

ns=""
out="restore-drill-$(date -u +%Y%m%dT%H%M%SZ).json"
while [ $# -gt 0 ]; do
  case "$1" in
    -ns) ns="$2"; shift 2 ;;
    -out) out="$2"; shift 2 ;;
    *) echo "usage: $0 [-ns NAME] [-out FILE]" >&2; exit 2 ;;
  esac
done

: "${SUTRA_DATABASE_URL:?set SUTRA_DATABASE_URL to the restored database}"
: "${SUTRA_GCS_BUCKET:?set SUTRA_GCS_BUCKET to the payload bucket}"

if [ -z "${SUTRA_BIN:-}" ]; then
  if command -v sutra >/dev/null 2>&1; then SUTRA_BIN=sutra; else SUTRA_BIN="go run ./cmd/sutra"; fi
fi

if [ -n "${METRICS_URL:-}" ]; then
  if ! metrics=$(curl -fsS "$METRICS_URL"); then
    echo "restore-drill: cannot read $METRICS_URL" >&2; exit 2
  fi
  if echo "$metrics" | grep -q '^sutra_payload_gc_mode{mode="on"} 1'; then
    echo "restore-drill: payload cleanup is ON on that server. Turn it off first (SUTRA_PAYLOAD_GC=off)." >&2
    exit 2
  fi
fi

args=(-json)
[ -n "$ns" ] && args+=(-ns "$ns")
echo "restore-drill: checking payload references (report: $out)" >&2
set +e
# shellcheck disable=SC2086 # SUTRA_BIN may be "go run ./cmd/sutra"
$SUTRA_BIN verify-payloads "${args[@]}" >"$out"
code=$?
set -e
# Objects that could not be checked (bucket errors) are not "missing", but the drill
# has not proved anything about them: fail.
if [ $code -eq 0 ] && ! grep -q '"Errors": 0' "$out"; then
  echo "restore-drill: some objects could not be checked (bucket errors); see $out and run again" >&2
  exit 2
fi
case $code in
  0) echo "restore-drill: OK, every payload reference resolves ($(grep -m1 '"Refs"' "$out" | tr -d ' ,'), $(grep -m1 '"Objects"' "$out" | tr -d ' ,'))" >&2 ;;
  1) echo "restore-drill: MISSING objects; see $out and runbook step 4 (restore from soft delete)" >&2 ;;
  *) echo "restore-drill: verify-payloads failed (exit $code)" >&2; code=2 ;;
esac
exit $code
