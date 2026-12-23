#!/bin/bash
# One isolated local trial. Each execution gets a new project and new volumes.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../.."
[[ $(uname -s) = Darwin ]]
base="$HOME/.local/share"
mkdir -p "$base"
d=$(mktemp -d "$base/sutra-ha-XXXXXXXX")
echo "Results: $d/out"
export COMPOSE_PROJECT_NAME=$(basename "$d" | tr A-Z a-z)
unset COMPOSE_FILE COMPOSE_PROFILES
case "${1:-trial}" in
  trial) export DURATION=1800 ;;
  endurance) export DURATION=172800 ;;
  *) echo "Use trial or endurance" >&2; exit 2 ;;
esac
echo "$DURATION" > "$d/duration"
export DB_PASS=$(openssl rand -hex 18)
export LAB_KEY=$(openssl rand -hex 22)
printf 'DB_PASS=%s\nLAB_KEY=%s\nDURATION=%s\n' "$DB_PASS" "$LAB_KEY" "$DURATION" > "$d/.env"
mkdir "$d/image" "$d/out"
git rev-parse HEAD > "$d/revision"
cp test/failover/{compose.yaml,nginx.conf,prepare.sh,monitor.py,launch.py,main.go} "$d/"
cp test/failover/Dockerfile "$d/image/"
case "$(docker info --format '{{.Architecture}}')" in
  aarch64|arm64) export GOARCH=arm64 ;;
  x86_64|amd64) export GOARCH=amd64 ;;
  *) exit 1 ;;
esac
export GOOS=linux CGO_ENABLED=0
go build -trimpath -o "$d/image/server" ./cmd/sutra
go build -trimpath -o "$d/image/worker" ./test/e2e/worker
go build -trimpath -o "$d/image/traffic" ./test/failover
chmod 755 "$d/image/"{server,worker,traffic}
cd "$d"
docker compose config -q
docker build -t "${COMPOSE_PROJECT_NAME}:trial" image
trap 'docker compose stop -t 6' EXIT
sh prepare.sh
docker compose up -d driver
for i in {1..30}; do [[ -s out/starts.tsv ]] && break; sleep 1; done
python3 launch.py
for i in {1..20}; do [[ -s out/status.json ]] && break; sleep 1; done
grep -q '"event": "sample"' out/status.json
trap - EXIT
cat out/status.json
