#!/bin/bash
# Run one trial on a Linux host from a bundle made by bundle.sh.
# Usage: sudo ./vm.sh trial|endurance   (run it under systemd-run so it survives logout)
set -euo pipefail
umask 077
bundle=$(cd "$(dirname "$0")" && pwd)
case "${1:-}" in trial) duration=1800 ;; endurance) duration=172800 ;; *) echo "Use trial or endurance" >&2; exit 2 ;; esac
export COMPOSE_PROJECT_NAME=sutra-ha-$(openssl rand -hex 4)
unset COMPOSE_FILE COMPOSE_PROFILES
d=$bundle/$COMPOSE_PROJECT_NAME
mkdir "$d" "$d/out" "$d/first" "$d/second"
cp "$bundle"/{revision,monitor.py,prepare.sh,nginx.conf,compose.yaml} "$d/"
cd "$d"
# Keep the databases on this disk instead of Docker's default location.
sed -i 's#\[first:/var#[./first:/var#; s#\[second:/var#[./second:/var#' compose.yaml
grep -q '\[./first:' compose.yaml && grep -q '\[./second:' compose.yaml
echo "$duration" > duration
printf 'DB_PASS=%s\nLAB_KEY=%s\nDURATION=%s\n' "$(openssl rand -hex 18)" "$(openssl rand -hex 22)" "$duration" > .env
chown 10001 out
docker compose config -q
docker build -q -t "$COMPOSE_PROJECT_NAME:trial" "$bundle/image"
trap 'docker compose stop -t 6' EXIT
sh prepare.sh
docker compose up -d driver
for i in {1..60}; do [[ -s out/starts.tsv ]] && break; sleep 1; done
test -s out/starts.tsv
echo "$d" > "$bundle/latest-$1"
python3 -u monitor.py >> out/events.jsonl 2>> errors.log
