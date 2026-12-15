# Run from a clean checkout with Docker Desktop in Linux container mode.
$ErrorActionPreference = 'Stop'
Set-Location (Split-Path $PSScriptRoot)
$out = Join-Path $HOME 'sutra-night-beta2'
if (Test-Path $out) { throw 'Preserve the existing benchmark folder before starting a fresh run.' }
$existing = docker ps -a --filter 'name=sutra-night-b2' -q
$volumes = docker volume ls --filter 'name=sutra-night-b2' -q
if ($LASTEXITCODE -or $existing -or $volumes) { throw 'Requires Docker and unused benchmark project names.' }
New-Item -ItemType Directory $out | Out-Null
docker run --rm --cpus 7 --memory 1800m -e GOFLAGS=-buildvcs=false -e CGO_ENABLED=0 -v "${PWD}:/src:ro" -v "${out}:/results" -v sutra-bench-mod:/go/pkg/mod -v sutra-bench-build:/root/.cache/go-build -w /src golang:1.27.5-bookworm sh -ec 'go build -o /results/worker ./test/e2e/worker && go build -o /results/load ./test/load'
if ($LASTEXITCODE) { throw 'Driver compilation failed' }
$dc = @('compose','-p','sutra-night-b2','-f','compose.release.yaml','-f','benchmarks/night.yml')
docker @dc up -d --wait postgres server
if ($LASTEXITCODE) { throw 'Stack startup failed' }
docker @dc exec -T postgres psql -U sutra -v ON_ERROR_STOP=1 -c 'create extension if not exists pg_stat_statements;'
if ($LASTEXITCODE) { throw 'Statistics extension failed' }
docker run -d --name sutra-night-b2-driver --network sutra-night-b2_default --memory 1500m -e GOMAXPROCS=4 -e GOMEMLIMIT=135MiB -v "${out}:/results" golang:1.27.5-bookworm /results/load -url http://server:7233 -db 'host=postgres port=5432 user=sutra password=local-only dbname=sutra sslmode=disable' -worker-bin /results/worker -chaos external -stack single -workers 4 -scenario C -rates 10,20,30,40,50,65,80,100,130,160,200,300 -step 45s -json /results/pilot.json -out /results/pilot.md
if ($LASTEXITCODE) { throw 'Pilot startup failed' }
$env:SUTRA_BENCH_DEADLINE = [DateTimeOffset]::UtcNow.AddHours(10).ToUnixTimeSeconds()
python -u benchmarks/night.py
if ($LASTEXITCODE) { throw 'Benchmark supervisor failed' }
python -u benchmarks/pressure.py
