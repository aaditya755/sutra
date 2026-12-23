#!/bin/bash
# Build a Linux amd64 bundle of one commit for vm.sh. Usage: bundle.sh <commit> <empty directory>
set -euo pipefail
cd "$(dirname "$0")/../.."
rev=$(git rev-parse --verify "$1^{commit}")
out=$2
mkdir -p "$out/image"
src=$(mktemp -d)
trap 'rm -rf "$src"' EXIT
git archive "$rev" | tar x -C "$src"
echo "$rev" > "$out/revision"
export GOOS=linux GOARCH=amd64 CGO_ENABLED=0
(cd "$src" && go build -trimpath -o "$out/image/server" ./cmd/sutra && go build -trimpath -o "$out/image/worker" ./test/e2e/worker)
# The load driver and the lab files come from the working tree.
go build -trimpath -o "$out/image/traffic" ./test/failover
cp test/failover/{monitor.py,prepare.sh,nginx.conf,compose.yaml,vm.sh} "$out/"
cp test/failover/Dockerfile "$out/image/"
chmod 755 "$out/vm.sh" "$out/image/"{server,worker,traffic}
