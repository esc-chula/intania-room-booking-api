SWAG_VERSION := v1.16.6
GOOSE_VERSION := v3.24.3
TOOLS_DIR := $(CURDIR)/.bin
SWAG := $(TOOLS_DIR)/swag
GOOSE := $(TOOLS_DIR)/goose
SWAG_ARGS := -g main.go -d ./cmd/api,./internal/adapter/primary/http,./internal/core/domain/auth,./internal/core/domain/user,./internal/core/domain/room,./internal/core/domain/sheetbooking --parseInternal

.PHONY: db-up db-down migrate-up migrate-down bootstrap-admin bootstrap-os import-rooms import-location-requests import-projects run fmt fmt-check vet test test-integration smoke smoke-container build tools swagger swagger-check check

SMOKE_IMAGE ?= room-api:smoke

db-up:
	docker compose up -d --wait db

db-down:
	docker compose down

migrate-up:
	@test -x "$(GOOSE)" || { echo 'Run make tools first.' >&2; exit 1; }
	@set -eu; if [ -z "$${DATABASE_URL:-}" ] && [ -f .env ]; then set -a; . ./.env; set +a; fi; \
		: "$${DATABASE_URL:?Set DATABASE_URL or create .env from .env.example}"; \
		"$(GOOSE)" -dir db/migrations postgres "$$DATABASE_URL" up

migrate-down:
	@test -x "$(GOOSE)" || { echo 'Run make tools first.' >&2; exit 1; }
	@set -eu; if [ -z "$${DATABASE_URL:-}" ] && [ -f .env ]; then set -a; . ./.env; set +a; fi; \
		: "$${DATABASE_URL:?Set DATABASE_URL or create .env from .env.example}"; \
		"$(GOOSE)" -dir db/migrations postgres "$$DATABASE_URL" down

bootstrap-admin:
	@set -eu; if [ -z "$${DATABASE_URL:-}" ] && [ -f .env ]; then set -a; . ./.env; set +a; fi; go run ./cmd/bootstrap-admin

bootstrap-os:
	@set -eu; if [ -z "$${DATABASE_URL:-}" ] && [ -f .env ]; then set -a; . ./.env; set +a; fi; go run ./cmd/bootstrap-os

import-rooms import-location-requests import-projects:
	@set -eu; set --; \
		if [ "$${DRY_RUN+x}" ]; then set -- "$$@" "DRY_RUN=$$DRY_RUN"; fi; \
		if [ "$${FROM_TODAY+x}" ]; then set -- "$$@" "FROM_TODAY=$$FROM_TODAY"; fi; \
		if [ "$${GOOGLE_SPREADSHEET_ID+x}" ]; then set -- "$$@" "GOOGLE_SPREADSHEET_ID=$$GOOGLE_SPREADSHEET_ID"; fi; \
		if [ "$${GOOGLE_SHEET_RANGE+x}" ]; then set -- "$$@" "GOOGLE_SHEET_RANGE=$$GOOGLE_SHEET_RANGE"; fi; \
		if [ -z "$${DATABASE_URL:-}" ] && [ -f .env ]; then set -a; . ./.env; set +a; fi; \
		env "$$@" go run ./cmd/$@

run:
	@test -f .env || { echo 'Create .env from .env.example first.' >&2; exit 1; }
	@set -eu; set -a; . ./.env; set +a; go run ./cmd/api

fmt:
	gofmt -w cmd internal docs

fmt-check:
	@set -eu; files=$$(gofmt -l cmd internal docs); test -z "$$files" || { echo "$$files"; exit 1; }

vet:
	go vet ./...

test:
	go test ./...

test-integration:
	@test -n "$${TEST_DATABASE_URL:-}" || { echo 'Set TEST_DATABASE_URL to a disposable PostgreSQL 18 database.' >&2; exit 1; }
	go test -count=1 -timeout=5m ./internal/adapter/secondary/repository/postgres

# Smoke checks create and remove their own PostgreSQL container and network.
smoke:
	go run ./cmd/smoke

smoke-container:
	docker build --platform linux/amd64 -t "$(SMOKE_IMAGE)" .
	go run ./cmd/smoke -image "$(SMOKE_IMAGE)"

build:
	go build ./cmd/api

tools:
	GOBIN="$(TOOLS_DIR)" go install github.com/swaggo/swag/cmd/swag@$(SWAG_VERSION)
	GOBIN="$(TOOLS_DIR)" go install github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION)

swagger:
	@test -x "$(SWAG)" || { echo 'Run make tools first.' >&2; exit 1; }
	@test "$$(go version -m "$(SWAG)" | awk '$$1 == "mod" && $$2 == "github.com/swaggo/swag" { print $$3 }')" = '$(SWAG_VERSION)' || { echo 'Run make tools to install Swaggo v1.16.6.' >&2; exit 1; }
	"$(SWAG)" init $(SWAG_ARGS) -o ./docs

swagger-check:
	@test -x "$(SWAG)" || { echo 'Run make tools first.' >&2; exit 1; }
	@test "$$(go version -m "$(SWAG)" | awk '$$1 == "mod" && $$2 == "github.com/swaggo/swag" { print $$3 }')" = '$(SWAG_VERSION)' || { echo 'Run make tools to install Swaggo v1.16.6.' >&2; exit 1; }
	@set -eu; temp=$$(mktemp -d); trap 'rm -rf "$$temp"' EXIT HUP INT TERM; \
		"$(SWAG)" init $(SWAG_ARGS) -o "$$temp/docs"; \
		for file in docs.go swagger.json swagger.yaml; do diff -u "docs/$$file" "$$temp/docs/$$file"; done

check: fmt-check vet test build swagger-check
