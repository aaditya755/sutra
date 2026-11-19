#!/usr/bin/env bash
# Step-load (scenario C) across pod sizes, to find the safe load of each.
#
#   test/capacity/sweep.sh "2:1:1g 2:2:2g:4 3:2:4g:2"   # replicas:cpus:memory[:postgres cpus]
#
# Each config gets a fresh stack. Reliability (e2e + L1-L8) is covered by run.sh;
# this only measures capacity. Results: docs/testing/results/<date>-capacity-<r>x<cpu>cpu.{json,md}
# Postgres gets PG_CPUS/PG_MEM (default 4 CPU / 8 GB). RATES overrides the step list.
set -uo pipefail
cd "$(dirname "$0")/../.."
configs=${1:?usage: sweep.sh "replicas:cpus:mem ..."}
date=$(date +%F)
out=docs/testing/results
export COMPOSE_FILE=deploy/compose/docker-compose.yml:deploy/compose/docker-compose.e2e.yml:deploy/compose/docker-compose.limits.yml
PG_CPUS_DEFAULT=${PG_CPUS:-4}
export PG_MEM=${PG_MEM:-8g}
rates=${RATES:-50,100,150,200,250,300,350,400,450,500,600,800,1000}
status=0
for c in $configs; do
  IFS=: read -r replicas cpus mem pg <<<"$c"
  export SUTRA_CPUS=$cpus SUTRA_MEM=$mem PG_CPUS=${pg:-${PG_CPUS_DEFAULT:-4}}
  if [ "$replicas" = 3 ]; then export COMPOSE_PROFILES=three; else export COMPOSE_PROFILES=; fi
  export CAP_LABEL="${replicas} x ${cpus} CPU / ${mem}, Postgres ${PG_CPUS} CPU / ${PG_MEM}"
  name=$date-capacity-${replicas}x${cpus}cpu-pg${PG_CPUS}
  echo "=== [$CAP_LABEL] fresh stack"
  # All profiles: a sutra-3 left from a 3-replica run must not survive into the next one.
  COMPOSE_PROFILES=three docker compose down -v --remove-orphans >/dev/null 2>&1
  docker compose up -d --build --wait || { echo "stack failed to start"; exit 1; }
  echo "# Capacity: $CAP_LABEL ($date)" > "$out/$name.md"
  echo "=== [$CAP_LABEL] step load C"
  go run ./test/load -scenario C -workers 8 -rates "$rates" -out "$out/$name.md" -json "$out/$name.json" || status=1
done
echo "=== sweep done, status $status"
exit $status
