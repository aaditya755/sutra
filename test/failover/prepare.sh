#!/bin/sh
set -eu
cd "$(dirname "$0")"
test -f revision && test -f .env || exit 1
for i in 1 2 3; do grep -q "server sutra-$i:7233" nginx.conf || { echo "nginx.conf must list sutra-$i" >&2; exit 1; }; done
docker compose up -d --wait primary
sql() { docker compose exec -T primary psql -U postgres -d lab -XAt -v ON_ERROR_STOP=1 -c "$1"; }
docker compose exec -T primary sh -ec 'rule="host replication postgres samenet scram-sha-256"; grep -Fxq "$rule" "$PGDATA/pg_hba.conf" || echo "$rule" >> "$PGDATA/pg_hba.conf"'
sql 'select pg_reload_conf()'
docker compose up -d --wait standby
sql "ALTER SYSTEM SET synchronous_standby_names='FIRST 1 (replica)'"
sql 'select pg_reload_conf()'
sleep 2
test "$(sql "select sync_state from pg_stat_replication where application_name='replica' and state='streaming'")" = sync
docker compose up -d --wait sutra-1
docker compose up -d --wait sutra-2 sutra-3
docker compose up -d --wait lb worker-a worker-b
