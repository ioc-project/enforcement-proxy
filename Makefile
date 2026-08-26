SHELL := /bin/sh
BACKEND := backend
.PHONY: build test proto-generate proto-lint docker-build-backend sidecar-build docs-beads-check run-dev run-dev-proxy run-dev-down
build:
	cd $(BACKEND) && go build ./...
test:
	cd $(BACKEND) && go test ./...
proto-generate:
	bash scripts/proto-generate.sh
proto-lint:
	docker run --rm -v "$(CURDIR):/workspace" -w /workspace/backend/api/spec ioc-enforcement-proxy-buf:dev lint
docker-build-backend:
	docker build --ssh default -f deployments/docker/Dockerfile.enforcement-proxy-builder -t ioc-enforcement-proxy-builder:dev .
sidecar-build:
	cd $(BACKEND)/cmd/ioc-sidecar-core && CGO_ENABLED=1 go build -buildmode=c-shared -o ioc_sidecar_core.so .
docs-beads-check:
	python3 scripts/check_docs_beads_consistency.py
run-dev:
	docker compose -f deployments/compose/enforcement-foundation.yaml up --build postgres operator
run-dev-proxy:
	docker compose -f deployments/compose/enforcement-foundation.yaml --profile proxy up --build
run-dev-down:
	docker compose -f deployments/compose/enforcement-foundation.yaml down
