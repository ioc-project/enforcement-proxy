SHELL := /bin/sh
BACKEND := backend

.PHONY: build test proto-generate proto-lint docker-build-backend sidecar-build docs-beads-check enforcement-proxy-runtime-up enforcement-proxy-runtime-down enforcement-proxy-runtime-config cf-stack-up cf-stack-down

build:
	cd $(BACKEND) && go build ./api/... ./internal/... ./pkg/... ./cmd/ioc-proxy-controller

test:
	cd $(BACKEND) && go test ./...
	python3 scripts/test_dev_commands.py
	python3 -m unittest tests/test_ci_workflow.py tests/test_envoy_composition_e2e.py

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

enforcement-proxy-runtime-up:
	bash scripts/run-enforcement-proxy-runtime.sh up

enforcement-proxy-runtime-down:
	bash scripts/run-enforcement-proxy-runtime.sh down

enforcement-proxy-runtime-config:
	bash scripts/run-enforcement-proxy-runtime.sh config

cf-stack-up:
	@test -d ../ioc-scale-cf-deployment || { echo "missing sibling checkout: ../ioc-scale-cf-deployment" >&2; exit 2; }
	@test -f ../ioc-scale-cf-deployment/.env || { echo "missing CF configuration: ../ioc-scale-cf-deployment/.env" >&2; exit 2; }
	docker compose --project-directory ../ioc-scale-cf-deployment -f ../ioc-scale-cf-deployment/docker-compose.yml up -d

cf-stack-down:
	@test -d ../ioc-scale-cf-deployment || { echo "missing sibling checkout: ../ioc-scale-cf-deployment" >&2; exit 2; }
	@test -f ../ioc-scale-cf-deployment/.env || { echo "missing CF configuration: ../ioc-scale-cf-deployment/.env" >&2; exit 2; }
	docker compose --project-directory ../ioc-scale-cf-deployment -f ../ioc-scale-cf-deployment/docker-compose.yml down

# Native SLIM code shares backend/go.mod and is enabled explicitly with -tags slim.
.PHONY: agentbridge-test
agentbridge-test:
	cd $(BACKEND) && go test -tags slim -race -timeout 60s ./cmd/ioc-agentbridge ./pkg/agentbridge ./internal/agentbridge/...

AGENTBRIDGE_IMAGE ?= ioc-enforcement-proxy-agentbridge:dev
.PHONY: agentbridge-image agentbridge-image-test
agentbridge-image:
	@test -n "$$GITHUB_TOKEN" || { echo "export GITHUB_TOKEN with read access to the private CF module" >&2; exit 2; }
	docker build --secret id=github_token,env=GITHUB_TOKEN -f deployments/docker/Dockerfile.ioc-agentbridge -t $(AGENTBRIDGE_IMAGE) .

agentbridge-image-test:
	@test -n "$$GITHUB_TOKEN" || { echo "export GITHUB_TOKEN with read access to the private CF module" >&2; exit 2; }
	docker build --secret id=github_token,env=GITHUB_TOKEN --target test -f deployments/docker/Dockerfile.ioc-agentbridge .

# Requires Docker and private-module credentials; no required suite may skip.
.PHONY: integration-images integration-test integration-cf
integration-images:
	@test -n "$$GITHUB_TOKEN" || { echo "export GITHUB_TOKEN with private CF module read access" >&2; exit 2; }
	docker build --secret id=github_token,env=GITHUB_TOKEN -f deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar -t ioc-integration-sidecar:dev .
	docker build --secret id=github_token,env=GITHUB_TOKEN --target build -f deployments/docker/Dockerfile.ioc-agentbridge -t ioc-integration-native:dev .
	docker build -f scripts/integration/Dockerfile.mcp -t ioc-integration-mcp:dev .

integration-test:
	python3 scripts/run_integration.py all
	python3 scripts/integration/composed_envoy_e2e.py

integration-cf:
	python3 scripts/run_integration.py live-cf
