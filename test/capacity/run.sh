#!/usr/bin/env bash
# Capacity + reliability run for one pod configuration, on the local Docker stack.
#
#   test/capacity/run.sh dev    # 2 replicas x 0.25 CPU / 256 MB  (values-development.yaml)
#   test/capacity/run.sh prod   # 3 replicas x 1 CPU / 512 MB     (values-production.yaml)
#
# Steps: fresh stack -> e2e suite (dev only: it assumes 2 replicas) -> load L1-L8 ->
# step load C (finds max sustainable rate) -> L9 open runs (prod only).
# Postgres gets PG_CPUS/PG_MEM (default 4 CPU / 8 GB) as a stand-in for Cloud SQL.
# Results go to docs/testing/results/<date>-capacity-<profile>.{md,json} and ...-e2e-<profile>.log
# Env: RATES (step list for C), SKIP_L9=1, OPEN_RUNS (L9 size, default 200000).
set -uo pipefail
cd "$(dirname "$0")/../.."

profile=${1:?usage: run.sh dev|prod}
date=$(date +%F)
out=docs/testing/results
export COMPOSE_FILE=deploy/compose/docker-compose.yml:deploy/compose/docker-compose.e2e.yml:deploy/compose/docker-compose.limits.yml
export PG_CPUS=${PG_CPUS:-4} PG_MEM=${PG_MEM:-8g}
case $profile in
  dev)  export SUTRA_CPUS=0.25 SUTRA_MEM=256m COMPOSE_PROFILES= ;  replicas=2 ;;
  prod) export SUTRA_CPUS=1    SUTRA_MEM=512m COMPOSE_PROFILES=three; replicas=3 ;;
  *) echo "unknown profile $profile"; exit 2 ;;
esac
export CAP_LABEL="$profile: ${replicas} x ${SUTRA_CPUS} CPU / ${SUTRA_MEM}, Postgres ${PG_CPUS} CPU / ${PG_MEM}"
md=$out/$date-capacity-$profile.md
echo "# Capacity run: $CAP_LABEL ($date)" > "$md"
status=0

fresh() {
  # All profiles: a sutra-3 left from a 3-replica run must not survive into the next one.
  COMPOSE_PROFILES=three docker compose down -v --remove-orphans >/dev/null 2>&1
  docker compose up -d --build --wait || { echo "stack failed to start"; exit 1; }
}

echo "=== [$profile] fresh stack"; fresh
if [ "$profile" = dev ]; then
  echo "=== [$profile] e2e"
  go test -tags e2e -count=1 -timeout 40m -v ./test/e2e/... > "$out/$date-e2e-$profile.log" 2>&1
  e2e=$?
  pass=$(grep -c '^--- PASS' "$out/$date-e2e-$profile.log"); fail=$(grep -c '^--- FAIL' "$out/$date-e2e-$profile.log")
  printf '\n## E2E on %s pods\n\n- %s passed, %s failed (log: %s-e2e-%s.log)\n' "$profile" "$pass" "$fail" "$date" "$profile" >> "$md"
  grep '^--- FAIL' "$out/$date-e2e-$profile.log" >> "$md"
  [ $e2e -eq 0 ] || status=1
  fresh # the e2e suite kills containers; start load tests clean
fi

echo "=== [$profile] load L1-L8"
go run ./test/load -scenario all -workers 6 -out "$md" || status=1
echo "=== [$profile] step load C"
go run ./test/load -scenario C -workers 8 -rates "${RATES:-25,50,100,150,200,300,400,500,600,800,1000,1200}" -out "$md" -json "$out/$date-capacity-$profile.json" || status=1
if [ "$profile" = prod ] && [ "${SKIP_L9:-}" != 1 ]; then
  echo "=== [$profile] L9 open runs"
  fresh
  go run ./test/load -scenario L9 -workers 8 -open "${OPEN_RUNS:-200000}" -out "$md" -json "$out/$date-open-runs-$profile.json" || status=1
fi
echo "=== [$profile] done, status $status"
exit $status
