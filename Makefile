SHELL := /bin/bash
-include .env
export

GOOSE := go run github.com/pressly/goose/v3/cmd/goose@v3.30.2 -dir db/migrations postgres "$$DATABASE_URL"
OAPI  := go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0

.PHONY: up down migrate migrate-down \
	generate generate-backend generate-web generate-mobile \
	lint lint-backend lint-web lint-mobile \
	test test-backend test-web test-mobile test-integration load-test

.env:
	cp .env.example .env

up: .env ## Start the API, worker and their services
	docker compose up --build -d

down: ## Stop everything; data is kept
	docker compose down

migrate:
	cd backend && $(GOOSE) up

migrate-down: ## Roll back one migration
	cd backend && $(GOOSE) down

generate: generate-backend generate-web generate-mobile
generate-backend: ## Needs sqlc 1.31.1
	cd backend && $(OAPI) -config oapi-codegen.yaml ../api/openapi.yaml && sqlc generate
generate-web:
	cd web && npm run generate
generate-mobile:
	cd mobile && dart run build_runner build

lint: lint-backend lint-web lint-mobile
lint-backend:
	cd backend && golangci-lint run
lint-web:
	cd web && npm run lint && npm run typecheck
lint-mobile:
	cd mobile && dart format --output=none --set-exit-if-changed lib test && flutter analyze

test: test-backend test-web test-mobile
test-backend:
	cd backend && go test -race ./...
test-web:
	cd web && npm test
test-mobile:
	cd mobile && flutter test

# Wipes and rebuilds the schema, so it only ever touches TEST_DATABASE_URL.
test-integration: ## Needs postgres, redis and storage from docker compose
	@: $${TEST_DATABASE_URL:?is not set, see .env.example}
	docker compose exec -T postgres sh -c 'dropdb -U $$POSTGRES_USER --if-exists lapak_test && createdb -U $$POSTGRES_USER lapak_test'
	cd backend && export DATABASE_URL="$$TEST_DATABASE_URL" STORAGE_BUCKET=lapak-test && \
		$(GOOSE) up && $(GOOSE) reset && $(GOOSE) up && \
		go test -race -tags integration -count=1 ./...

LOAD := docker compose --env-file .env.example -f docker-compose.yml -f loadtest/compose.yml

# About 2 minutes. Has its own containers and data, and removes them. PAUSE=0 lets
# users go on without waiting, DURATION=60s makes each of the three phases longer.
load-test:
	$(LOAD) down -v
	$(LOAD) up --build -d --wait api worker payments
	$(LOAD) exec -T postgres sh -c 'psql -q -U $$POSTGRES_USER -d $$POSTGRES_DB -f /seed.sql'
	$(LOAD) run --rm k6; status=$$?; $(LOAD) down -v; exit $$status
