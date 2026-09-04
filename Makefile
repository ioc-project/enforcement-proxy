SHELL := /bin/sh
BACKEND := backend

.PHONY: build test proto-generate proto-lint docker-build-backend sidecar-build docs-beads-check run-dev run-dev-down run-dev-postgres run-dev-controller enforcement-runtime-up enforcement-runtime-down enforcement-runtime-config

build:
	cd $(BACKEND) && go build ./...

test:
	cd $(BACKEND) && go test ./...
	cd $(BACKEND)/cmd/ioc-sidecar-core && GOPRIVATE=github.com/cisco-eti/* GONOSUMDB=github.com/cisco-eti/* go test ./...
	python3 scripts/test_dev_commands.py

proto-generate:
	bash scripts/proto-generate.sh

proto-lint:
	docker run --rm -v "$(CURDIR):/workspace" -w /workspace/backend/api/spec ioc-enforcement-proxy-buf:dev lint

docker-build-backend:
	docker build --ssh default -f deployments/docker/Dockerfile.enforcement-proxy-builder -t ioc-enforcement-proxy-builder:dev .

sidecar-build:
	docker build --ssh default -f deployments/docker/Dockerfile.ioc-sidecar-core -t ioc-sidecar-core:dev .

docs-beads-check:
	python3 scripts/check_docs_beads_consistency.py

run-dev:
	docker compose -f deployments/compose/enforcement-foundation.yaml up --build postgres controller

run-dev-postgres:
	docker compose -f deployments/compose/enforcement-foundation.yaml up postgres

run-dev-controller:
	DB_HOST=$${DB_HOST:-localhost} DB_PORT=$${DB_PORT:-5432} DB_USERNAME=$${DB_USERNAME:-postgres} DB_NAME=$${DB_NAME:-ioc_enforcement_proxy} \
		sh -c 'cd $(BACKEND) && go run ./cmd/ioc-proxy-controller/'

run-dev-down:
	docker compose -f deployments/compose/enforcement-foundation.yaml down

enforcement-runtime-up:
	bash scripts/run-enforcement-runtime.sh up

enforcement-runtime-down:
	bash scripts/run-enforcement-runtime.sh down

enforcement-runtime-config:
	bash scripts/run-enforcement-runtime.sh config
