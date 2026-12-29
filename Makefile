COMPOSE ?= docker compose
BACKEND_DIR := backend
WEB_DIR := web
FLUTTER_DIR := clients/flutter
NPM ?= npm
NODE ?= node
FLUTTER ?= flutter
PYTHON ?= python3
SHELLCHECK ?= shellcheck

.DEFAULT_GOAL := help

.PHONY: help build test test-race test-all vet fmt web-build web-test web-typecheck \
	flutter-analyze flutter-test flutter-test-all up down logs ps backup restore \
	init-env smoke cross-stack verify-openapi release-check

help:
	@echo "MusicBox targets:"
	@echo "  make init-env          Generate .env with strong random secrets (chmod 600)"
	@echo "  make build             Build backend binary (backend/musicbox)"
	@echo "  make test              Run backend Go tests (DB tests need MUSICBOX_TEST_DATABASE_URL)"
	@echo "  make test-race         Run backend Go tests with -race"
	@echo "  make vet               Run go vet"
	@echo "  make fmt               Format backend Go code"
	@echo "  make web-build         Build web client (web/dist)"
	@echo "  make web-test          Run web client tests"
	@echo "  make web-typecheck     Type-check web client"
	@echo "  make flutter-analyze   Run flutter analyze (FLUTTER=/path/to/flutter)"
	@echo "  make flutter-test      Run flutter unit/widget tests"
	@echo "  make test-all          Run backend -race tests, web checks/build, flutter analyze/test"
	@echo "  make up                Start full self-contained stack (docker compose up -d --build)"
	@echo "  make down              Stop stack (named volumes kept)"
	@echo "  make logs              Follow container logs"
	@echo "  make ps                Show container status"
	@echo "  make backup            Verified PostgreSQL backup (scripts/backup.sh)"
	@echo "  make restore BACKUP=path/to/musicbox-....sql.gz [RESTORE_ARGS='--yes']"
	@echo "                         Two-phase atomic database restore"
	@echo "  make smoke             Run HTTP smoke checks (SMOKE_ARGS='--base-url http://127.0.0.1:8080 --require-library')"
	@echo "  make cross-stack       Deep cross-stack + browser check (BASE_URL=... ADMIN_USER=... ADMIN_PASSWORD=...)"
	@echo "  make verify-openapi    Check OpenAPI 3.1, refs and backend router parity"
	@echo "  make release-check     Full pre-release gate (requires MUSICBOX_TEST_DATABASE_URL)"
	@echo "Variables: COMPOSE='docker compose', FLUTTER=flutter, NPM=npm, PYTHON=python3"

build:
	cd $(BACKEND_DIR) && go build -o musicbox ./cmd/server

test:
	cd $(BACKEND_DIR) && go test ./...

test-race:
	cd $(BACKEND_DIR) && go test -race -count=1 ./...

vet:
	cd $(BACKEND_DIR) && go vet ./...

fmt:
	cd $(BACKEND_DIR) && gofmt -w .

web-build:
	cd $(WEB_DIR) && $(NPM) run build

web-test:
	cd $(WEB_DIR) && $(NPM) run test

web-typecheck:
	cd $(WEB_DIR) && $(NPM) run typecheck

flutter-analyze:
	cd $(FLUTTER_DIR) && $(FLUTTER) analyze

flutter-test:
	cd $(FLUTTER_DIR) && $(FLUTTER) test

test-all:
	$(MAKE) test-race
	$(MAKE) web-typecheck
	$(MAKE) web-test
	$(MAKE) web-build
	$(MAKE) flutter-analyze
	$(MAKE) flutter-test

up:
	$(COMPOSE) up -d --build

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f

ps:
	$(COMPOSE) ps

init-env:
	./scripts/init-env.sh

backup:
	./scripts/backup.sh

restore:
	@if [ -z "$(BACKUP)" ]; then echo "Usage: make restore BACKUP=backups/musicbox-YYYYMMDD-HHMMSS.sql.gz [RESTORE_ARGS='--yes']"; exit 2; fi
	./scripts/restore.sh $(RESTORE_ARGS) "$(BACKUP)"

smoke:
	./scripts/smoke-stack.sh $(SMOKE_ARGS)

cross-stack:
	$(NODE) scripts/cross-stack-verify.cjs

verify-openapi:
	$(PYTHON) scripts/verify-openapi.py --include-infra --strict-param-names --strict-security

release-check:
	@if [ -z "$$MUSICBOX_TEST_DATABASE_URL" ]; then \
		echo "ERROR: MUSICBOX_TEST_DATABASE_URL must point to a DEDICATED disposable PostgreSQL test DB (integration tests TRUNCATE tables)."; \
		exit 1; \
	fi
	@echo "== Backend vet + race tests (with PostgreSQL integration tests) =="
	cd $(BACKEND_DIR) && MUSICBOX_TEST_DATABASE_URL="$${MUSICBOX_TEST_DATABASE_URL}" go vet ./... && MUSICBOX_TEST_DATABASE_URL="$${MUSICBOX_TEST_DATABASE_URL}" go test -race -count=1 ./...
	@echo "== Migration up/down pairs =="
	cd $(BACKEND_DIR) && MUSICBOX_TEST_DATABASE_URL="$${MUSICBOX_TEST_DATABASE_URL}" go test -count=1 ./migrations/... -v
	@echo "== Web typecheck, unit tests, production build =="
	cd $(WEB_DIR) && $(NPM) run typecheck && $(NPM) run test && $(NPM) run build
	@echo "== OpenAPI parity =="
	$(PYTHON) scripts/verify-openapi.py --include-infra --strict-param-names --strict-security
	@echo "== Shell script syntax & lint =="
	bash -n scripts/*.sh deploy/docker/musicbox-resolver.sh
	@if command -v $(SHELLCHECK) >/dev/null 2>&1; then $(SHELLCHECK) scripts/*.sh deploy/docker/musicbox-resolver.sh; else echo "NOTE: shellcheck not installed — skipped shellcheck lint"; fi
	@echo "== Flutter analyze & unit tests (when flutter available) =="
	@if command -v $(FLUTTER) >/dev/null 2>&1; then cd $(FLUTTER_DIR) && $(FLUTTER) analyze && $(FLUTTER) test; else echo "NOTE: flutter not found — skipped flutter checks (CI runs them on native runners)"; fi
	@echo "release-check: PASSED local gates. Native Android, Linux and Windows release builds are verified in CI (.github/workflows/ci.yml)."
