.DEFAULT_GOAL := help
.PHONY: help run test fuzz lint sqlc sqlc-check vuln deploy-check ci build-linux

# Version stamped into the binary (-X main.version), logged at startup. Short git sha, same as deploy/scripts/release/deploy.sh
# (docs/ops/deploy.md §5). Release builds pass VERSION=v<content of ./VERSION> (release.yml, deploy.md §9a.1).
GOARCH ?= amd64
VERSION ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)

# Dev tools are pinned by the `tool` directive in go.mod (run via `go tool`).

help:
	@echo "targets: run test fuzz lint sqlc sqlc-check vuln deploy-check ci build-linux"

run: ## Run locally; reads .env if present
	@set -a; [ -f .env ] && . ./.env; set +a; \
		mkdir -p "$$(dirname "$${DB_PATH:-./data/db/pokepoke.db}")"; \
		go run -ldflags "-X main.version=$(VERSION)" ./cmd/server

test:
	go test -race -cover ./...
	# Speed of /admin/crm/journeys and /admin/crm/segments with 50,000 events: only meaningful without -race.
	go test -run FiftyThousand ./internal/admin/pages/...

# A short fuzz run (chatbot, segment SQL) on top of the seeds `go test` always runs.
fuzz:
	go test -run '^$$' -fuzz FuzzAnswer -fuzztime 10s ./internal/feature/chatbot
	go test -run '^$$' -fuzz 'FuzzSegment$$' -fuzztime 10s ./internal/feature/crm/segment

lint:
	go vet ./...
	go tool golangci-lint run

# sqlc (pinned by `tool` in go.mod) generates internal/platform/db/sqlc from internal/platform/db/{migrations,queries}.
sqlc: ## Regenerate internal/platform/db/sqlc
	go tool sqlc generate

sqlc-check: ## Fail if the generated code is out of date (also checks queries compile)
	go tool sqlc diff

vuln:
	go tool govulncheck ./...

# Script deploy/ (shellcheck, bash -n, plutil, bootstrap --dry-run, restore / pull-backup / provision / secrets / duckdns với ssh giả). Cần shellcheck + sqlite3.
deploy-check:
	deploy/test/run.sh

# Everything CI runs.
ci: lint sqlc-check test fuzz vuln deploy-check

build-linux: ## Static linux/amd64 binary for the VPS -> dist/pokepoke-backend
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath -buildvcs=false \
		-ldflags "-s -w -X main.version=$(VERSION)" -o dist/pokepoke-backend ./cmd/server
