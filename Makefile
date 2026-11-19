COMPOSE      := docker compose -f deploy/compose/docker-compose.yml
COMPOSE_E2E  := docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.e2e.yml
COMPOSE_LOAD := docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.load.yml

.PHONY: help build build-all dev down logs test e2e load lint fmt web

help:            ## Show this help
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

build:           ## Build the sutra binary into bin/
	go build -o bin/sutra ./cmd/sutra

dev:             ## Start Postgres + Sutra server in Docker
	$(COMPOSE) up -d --build

down:            ## Stop and remove the local stack (keeps nothing)
	$(COMPOSE) down -v

logs:            ## Follow server logs
	$(COMPOSE) logs -f sutra

test:            ## Unit tests
	go test -race ./internal/...
	cd sdk && go test -race ./...

e2e:             ## End-to-end tests in Docker, including failure cases
	$(COMPOSE_E2E) up -d --build --wait
	go test -tags e2e -count=1 -timeout 30m -v ./test/e2e/... > test/e2e/last-run.log 2>&1; status=$$?; cat test/e2e/last-run.log; exit $$status

load:            ## Load test in Docker
	go run ./test/load -scenario all

lint:            ## go vet + gofmt check
	go vet ./...
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

fmt:             ## Format Go code
	gofmt -w .

web:             ## Build the console and copy it into the binary's embed folder
	cd web && npm ci && npm run build
	find internal/ui/dist -mindepth 1 ! -name placeholder.html -delete && cp -r web/dist/. internal/ui/dist/

build-all: web build ## Console + binary
