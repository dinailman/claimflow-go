export OWNER_DATABASE_URL ?= postgres://claimflow:owner-dev-password@localhost:15440/claimflow?sslmode=disable
export DATABASE_URL ?= postgres://claimflow_app:app-dev-password@localhost:15440/claimflow?sslmode=disable

# The share of right categories, from 0 to 1, below which a replay fails. 0 sets no minimum.
# Set it slightly below the first live score.
EVALS_MIN_CATEGORY_ACCURACY := 0.92

.PHONY: up down check test test-integration evals-live evals-replay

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

evals-live: ## Asks the real model and may cost money. Needs GEMINI_API_KEY in the environment
	go run ./cmd/evals live

evals-replay: ## Scores the recorded responses. Needs no key or network
	@go run ./cmd/evals replay -min-category-accuracy $(EVALS_MIN_CATEGORY_ACCURACY)
