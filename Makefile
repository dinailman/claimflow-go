export OWNER_DATABASE_URL ?= postgres://claimflow:owner-dev-password@localhost:15440/claimflow?sslmode=disable
export DATABASE_URL ?= postgres://claimflow_app:app-dev-password@localhost:15440/claimflow?sslmode=disable

.PHONY: up down check test test-integration

up: ## Build and start everything at http://localhost:8090
	docker compose up -d --build

down:
	docker compose down

check: ## Formatting and vet, including integration-tagged code
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go vet ./...
	go vet -tags=integration ./...

test: ## Needs no database, network or API key
	go test -race ./...

test-integration: ## Starts PostgreSQL if it is not running
	docker compose up -d --wait postgres
	go test -race -count=1 -tags=integration ./...
