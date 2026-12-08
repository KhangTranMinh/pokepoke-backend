.DEFAULT_GOAL := help
.PHONY: help run test lint vuln ci build-linux

# Version stamped into the binary (-X main.version), logged at startup. Short git sha, same as deploy/deploy.sh (docs/deploy.md §5).
GOARCH ?= amd64
VERSION ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)

# Dev tools are pinned by the `tool` directive in go.mod (run via `go tool`).

help:
	@echo "targets: run test lint vuln ci build-linux"

run: ## Run locally; reads .env if present
	@set -a; [ -f .env ] && . ./.env; set +a; \
		go run -ldflags "-X main.version=$(VERSION)" ./cmd/server

test:
	go test -race -cover ./...

lint:
	go vet ./...
	go tool golangci-lint run

vuln:
	go tool govulncheck ./...

# Everything CI runs. (sqlc diff is added in B02.)
ci: lint test vuln

build-linux: ## Static linux/amd64 binary for the VPS -> dist/pokepoke-backend
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath \
		-ldflags "-s -w -X main.version=$(VERSION)" -o dist/pokepoke-backend ./cmd/server
