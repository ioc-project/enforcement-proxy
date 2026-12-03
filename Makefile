# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

SHELL := /bin/sh
.DEFAULT_GOAL := build
BACKEND := backend
GO_VERSION ?= 1.26.11
SIDECAR_IMAGE ?= ioc-enforcement-sidecar:$(if $(ENFORCEMENT_SIDECAR_TAG),$(ENFORCEMENT_SIDECAR_TAG),dev)
MINIKUBE_PROFILE ?= minikube
KUBERNETES_NAMESPACE ?= ioc-enforcement
KUBERNETES_RELEASE ?= ep
KUBERNETES_VALUES ?=
KUBERNETES_PURGE ?= false

# Public demo interface.
name ?=
adapter ?=
infra ?= docker
action ?= up
build ?= true
images ?=
bootstrap ?= yes
identity ?=
recover_mas_id ?=
demo: export name := $(name)
demo: export adapter := $(adapter)
demo: export infra := $(infra)
demo: export action := $(action)
demo: export DEMO_BUILD := $(build)
demo: export DEMO_IMAGES := $(if $(images),$(images),$(DEMO_IMAGES))
demo: export DEMO_BOOTSTRAP := $(bootstrap)
demo: export DEMO_IDENTITY_FILE := $(identity)
demo: export DEMO_RECOVER_MAS_ID := $(recover_mas_id)
.PHONY: demo demo-help help
demo:
	bash scripts/demos/demo.sh "$$name" "$$action" "$$adapter" "$$infra"
demo-help:
	bash scripts/demos/demo.sh --help
dev: build = false
dev: export DEV_INFRA := $(infra)
dev: export DEV_BUILD := $(build)
dev: export action := $(action)
.PHONY: dev dev-help
dev:
	$(if $(filter command line environment override,$(origin adapter)),$(if $(strip $(adapter)),$(error Set RUNTIME_ADAPTER in the installation environment; dev accepts no adapter override)))
	$(if $(strip $(images)),$(error Set RUNTIME_IMAGES in the installation environment; dev accepts no image-mode override))
	bash scripts/runtime/run-enforcement-proxy-runtime.sh "$$action"
dev-help:
	bash scripts/runtime/run-enforcement-proxy-runtime.sh --help
help: demo-help
	@echo "Runtime: make dev action=up|doctor|config|build|status|logs|down build=true|false"
	@echo "Minikube: make minikube-run images=local|pull build=true|false | make minikube-image-refs"
	@echo "Development: make check | make build | make test | make docs-beads-check"
	@echo "Applications: make demo-test"
	@echo "Images: make sidecar-build | make shadi-verifier-image | make shadi-host-image"
	@echo "Deployment checks: make helm-lint helm-template"
	@echo "Qualification: make integration-test | make shadi-integration (requires Docker)"

.PHONY: build test proto-generate proto-lint sidecar-build docs-beads-check cf-stack-up cf-stack-down
.PHONY: check lint python-test backend-test demo-unit-test
.PHONY: shadi-tools shadi-test shadi-verifier-image license-headers
.PHONY: shadi-integration

shadi-integration:
	python3 scripts/integration/shadi_verifier_e2e.py

shadi-tools:
	docker build -f deployments/docker/Dockerfile.shadi-tools -t ioc-enforcement-shadi-tools:dev .

# Cargo registry, checkouts and target directory: named volumes locally; CI passes host directories it caches.
SHADI_CACHE_MOUNTS ?= -v ioc-agentverifier-cargo:/usr/local/cargo/registry -v ioc-agentverifier-git:/usr/local/cargo/git -v ioc-enforcement-shadi-rust-target:/workspace/target

shadi-test: shadi-tools
	docker run --rm -v "$(CURDIR):/workspace" $(SHADI_CACHE_MOUNTS) ioc-enforcement-shadi-tools:dev sh -c 'cargo fmt --all --check && cargo test --locked --workspace && cargo clippy --locked --workspace --all-targets -- -D warnings'

build:
	cd $(BACKEND) && go build ./api/... ./internal/... ./pkg/... ./cmd/ioc-shadi-verifier ./cmd/ioc-openshell-middleware ./cmd/ioc-operator ./cmd/ioc-node-guard ./cmd/ioc-proxy-entrypoint

backend-test:
	cd $(BACKEND) && go test ./...
python-test:
	python3 -m unittest discover -s tests
test: backend-test python-test
# Adds missing SPDX headers and fails when either hook modifies files.
license-headers:
	pre-commit run addlicense --all-files --show-diff-on-failure
	pre-commit run addlicense-extra --all-files --show-diff-on-failure
lint:
	@test -z "$$(find backend demos -name '*.go' -not -path '*/node_modules/*' -print0 | xargs -0 gofmt -l)" || { echo "Go files need gofmt"; exit 1; }
	cd $(BACKEND) && go vet ./...
	@find scripts -name '*.sh' -exec bash -n {} \;
check: lint build test docs-beads-check

proto-generate:
	bash scripts/proto/proto-generate.sh

.PHONY: openshell-proto-generate
openshell-proto-generate:
	docker run --rm --user "$$(id -u):$$(id -g)" -e HOME=/tmp -e XDG_CACHE_HOME=/tmp/.cache -v "$(CURDIR):/workspace" -w /workspace/backend/third_party/openshell ioc-enforcement-proxy-buf:dev generate

proto-lint:
	docker run --rm -v "$(CURDIR):/workspace" -w /workspace/backend/third_party/openshell ioc-enforcement-proxy-buf:dev lint

sidecar-build:
	docker build --build-arg GO_VERSION=$(GO_VERSION) -f deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar -t $(SIDECAR_IMAGE) .

docs-beads-check:
	python3 scripts/docs/check_docs_beads_consistency.py

cf-stack-up:
	@test -f ../cognition-fabric/.env || { echo "missing CF configuration: ../cognition-fabric/.env" >&2; exit 2; }
	docker compose --project-directory ../cognition-fabric/deploy --env-file ../cognition-fabric/.env -f ../cognition-fabric/deploy/docker-compose.yml up -d

cf-stack-down:
	@test -f ../cognition-fabric/.env || { echo "missing CF configuration: ../cognition-fabric/.env" >&2; exit 2; }
	docker compose --project-directory ../cognition-fabric/deploy --env-file ../cognition-fabric/.env -f ../cognition-fabric/deploy/docker-compose.yml down

# The Go adapter authorizes senders; the reusable Rust host owns SLIM transport.
SHADI_VERIFIER_IMAGE ?= ioc-enforcement-shadi-verifier:$(if $(ENFORCEMENT_SHADI_TAG),$(ENFORCEMENT_SHADI_TAG),dev)
SHADI_HOST_IMAGE ?= ioc-enforcement-shadi-host:$(if $(ENFORCEMENT_SHADI_HOST_TAG),$(ENFORCEMENT_SHADI_HOST_TAG),dev)
OPENSHELL_MIDDLEWARE_IMAGE ?= ioc-enforcement-openshell-middleware:$(if $(ENFORCEMENT_OPENSHELL_TAG),$(ENFORCEMENT_OPENSHELL_TAG),dev)
.PHONY: openshell-middleware-image openshell-middleware-image-test
openshell-middleware-image:
	docker build --build-arg GO_VERSION=$(GO_VERSION) -f deployments/docker/Dockerfile.ioc-openshell-middleware -t $(OPENSHELL_MIDDLEWARE_IMAGE) .

openshell-middleware-image-test:
	docker build --build-arg GO_VERSION=$(GO_VERSION) --target test -f deployments/docker/Dockerfile.ioc-openshell-middleware .
.PHONY: shadi-verifier-image shadi-verifier-image-test shadi-host-image
shadi-verifier-image:
	docker build --build-arg GO_VERSION=$(GO_VERSION) -f deployments/docker/Dockerfile.ioc-shadi-verifier -t $(SHADI_VERIFIER_IMAGE) .

shadi-verifier-image-test:
	docker build --build-arg GO_VERSION=$(GO_VERSION) --target test -f deployments/docker/Dockerfile.ioc-shadi-verifier .

# The trusted host owns SLIM transport.
shadi-host-image:
	docker build -f deployments/docker/Dockerfile.ioc-shadi-host -t $(SHADI_HOST_IMAGE) .

NODE_GUARD_IMAGE ?= ioc-node-guard:$(if $(ENFORCEMENT_NODE_GUARD_TAG),$(ENFORCEMENT_NODE_GUARD_TAG),dev)
ENVOY_RUNTIME_IMAGE ?= ioc-enforcement-envoy-runtime:$(if $(ENFORCEMENT_ENVOY_RUNTIME_TAG),$(ENFORCEMENT_ENVOY_RUNTIME_TAG),dev)
.PHONY: node-guard-image envoy-runtime-image
node-guard-image:
	docker build --build-arg GO_VERSION=$(GO_VERSION) -f deployments/docker/Dockerfile.ioc-node-guard -t $(NODE_GUARD_IMAGE) .
envoy-runtime-image:
	docker build --build-arg GO_VERSION=$(GO_VERSION) -f deployments/docker/Dockerfile.ioc-envoy-runtime -t $(ENVOY_RUNTIME_IMAGE) .

# Requires Docker; no required suite may skip.
# CI may explicitly reuse images loaded from its current-source build artifacts.
INTEGRATION_IMAGES_PREBUILT ?= 0
.PHONY: integration-images integration-test integration-cf integration-services integration-envoy integration-shadi integration-controller-image integration-mcp-image
integration-images:
	docker build -f deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar -t ioc-integration-sidecar:dev .

integration-test: integration-services integration-envoy integration-shadi integration-openshell

integration-services:
	python3 scripts/integration/run_integration.py all

CONTROLLER_OPERATOR_DOCKER_IMAGE ?= ioc-operator-docker:integration
CONTROLLER_APPLICATION_IMAGE ?= ioc-controller-application:integration
ifeq ($(INTEGRATION_IMAGES_PREBUILT),1)
integration-controller-image:
	docker image inspect $(CONTROLLER_OPERATOR_DOCKER_IMAGE)
	docker image inspect $(CONTROLLER_APPLICATION_IMAGE)
else
integration-controller-image:
	docker build --target docker-runtime -f deployments/docker/Dockerfile.ioc-operator -t $(CONTROLLER_OPERATOR_DOCKER_IMAGE) .
	docker build --target posix-runtime -f scripts/integration/Dockerfile.fixture -t $(CONTROLLER_APPLICATION_IMAGE) .
endif

SLIM_MCP_HOST_IMAGE ?= ioc-enforcement-slim-mcp-host:dev
integration-mcp-image:
ifeq ($(INTEGRATION_IMAGES_PREBUILT),1)
	docker image inspect $(SLIM_MCP_HOST_IMAGE)
else
	docker build -f deployments/docker/Dockerfile.ioc-slim-mcp-host -t $(SLIM_MCP_HOST_IMAGE) .
endif

integration-envoy:
	python3 scripts/integration/composed_envoy_e2e.py$(if $(filter 1,$(INTEGRATION_IMAGES_PREBUILT)), --skip-build)
	$(MAKE) integration-controller-image
	CONTROLLER_APPLICATION_IMAGE=$(CONTROLLER_APPLICATION_IMAGE) CONTROLLER_OPERATOR_DOCKER_IMAGE=$(CONTROLLER_OPERATOR_DOCKER_IMAGE) python3 scripts/integration/canonical_controller_e2e.py --adapter envoy
	CONTROLLER_APPLICATION_IMAGE=$(CONTROLLER_APPLICATION_IMAGE) CONTROLLER_OPERATOR_DOCKER_IMAGE=$(CONTROLLER_OPERATOR_DOCKER_IMAGE) python3 scripts/integration/canonical_mcp_e2e.py --adapter envoy

# Opt-in real Envoy response barrier, plus a deliberately unsafe 103 negative control.
# Use images already qualified/built from this checkout; CFN/CE are not touched.
RESPONSE_TEST_PYTHON ?= python3
RESPONSE_TEST_NETWORK ?=
RESPONSE_TEST_SUBNET ?=
RESPONSE_TEST_ARGS = --plugin-image "$(SIDECAR_IMAGE)" --envoy-image "$(ENVOY_RUNTIME_IMAGE)" --fixture-binary integration-results/response-barrier/fixture $(if $(RESPONSE_TEST_NETWORK),--network "$(RESPONSE_TEST_NETWORK)",$(if $(RESPONSE_TEST_SUBNET),--subnet "$(RESPONSE_TEST_SUBNET)"))
.PHONY: integration-response
integration-response:
	mkdir -p integration-results/response-barrier
	arch="$$(docker image inspect --format '{{.Architecture}}' "$(ENVOY_RUNTIME_IMAGE)")"; cd backend && CGO_ENABLED=0 GOOS=linux GOARCH="$$arch" go build -o ../integration-results/response-barrier/fixture ./tests/fixtures/responsebarrier
	$(RESPONSE_TEST_PYTHON) scripts/integration/noa_response_barrier.py $(RESPONSE_TEST_ARGS)
	$(RESPONSE_TEST_PYTHON) scripts/integration/noa_response_barrier.py $(RESPONSE_TEST_ARGS) --proxy-100-continue --expect-leak

integration-shadi:
	python3 scripts/integration/shadi_verifier_e2e.py$(if $(filter 1,$(INTEGRATION_IMAGES_PREBUILT)), --skip-build)
	$(MAKE) integration-controller-image
	CONTROLLER_APPLICATION_IMAGE=$(CONTROLLER_APPLICATION_IMAGE) CONTROLLER_OPERATOR_DOCKER_IMAGE=$(CONTROLLER_OPERATOR_DOCKER_IMAGE) python3 scripts/integration/canonical_controller_e2e.py --adapter shadi
	$(MAKE) integration-mcp-image
	CONTROLLER_APPLICATION_IMAGE=$(CONTROLLER_APPLICATION_IMAGE) CONTROLLER_OPERATOR_DOCKER_IMAGE=$(CONTROLLER_OPERATOR_DOCKER_IMAGE) SLIM_MCP_HOST_IMAGE=$(SLIM_MCP_HOST_IMAGE) python3 scripts/integration/canonical_mcp_e2e.py --adapter shadi

# Native OpenShell qualification uses isolated Docker resources and protocol fixtures.
OPENSHELL_APPLICATION_IMAGE ?= ioc-openshell-application:integration
OPENSHELL_INTEGRATION_MIDDLEWARE_IMAGE ?= ioc-enforcement-openshell-middleware:integration
.PHONY: integration-openshell integration-openshell-image
integration-openshell-image:
ifeq ($(INTEGRATION_IMAGES_PREBUILT),1)
	docker image inspect $(OPENSHELL_APPLICATION_IMAGE)
	docker image inspect $(OPENSHELL_INTEGRATION_MIDDLEWARE_IMAGE)
else
	docker build -t $(OPENSHELL_APPLICATION_IMAGE) scripts/integration/openshell/application
	$(MAKE) openshell-middleware-image OPENSHELL_MIDDLEWARE_IMAGE=$(OPENSHELL_INTEGRATION_MIDDLEWARE_IMAGE)
endif

integration-openshell:
	$(MAKE) integration-controller-image
	$(MAKE) integration-openshell-image
	CONTROLLER_APPLICATION_IMAGE=$(CONTROLLER_APPLICATION_IMAGE) CONTROLLER_OPERATOR_DOCKER_IMAGE=$(CONTROLLER_OPERATOR_DOCKER_IMAGE) OPENSHELL_APPLICATION_IMAGE=$(OPENSHELL_APPLICATION_IMAGE) OPENSHELL_MIDDLEWARE_IMAGE=$(OPENSHELL_INTEGRATION_MIDDLEWARE_IMAGE) python3 scripts/integration/openshell_e2e.py

integration-cf:
	python3 scripts/integration/run_integration.py live-cf

# Fixture gates; neither target qualifies a semantic CE or network MLS.
.PHONY: demo-test
demo-unit-test:
	python3 -m unittest tests.demos.test_integration
	python3 -m unittest tests.demos.test_onboarding
demo-test: demo-unit-test
	cd demos/docker-compose/noa/ui && npm test && npm run build && npm run lint
	python3 -m unittest tests.demos.test_compose

# Offline chart checks use test inputs; deployments always require owner inputs.
.PHONY: helm-lint helm-template kubernetes-images minikube-images minikube-image-refs minikube-load minikube-deploy minikube-run minikube-status minikube-down
helm-lint:
	helm lint deployments/helm/ioc-enforcement-proxy -f deployments/helm/ioc-enforcement-proxy/tests/operator-values.yaml
	python3 -m unittest tests.deployments.test_kubernetes_chart

helm-template:
	@test -n "$(KUBERNETES_VALUES)" -a -f "$(KUBERNETES_VALUES)" || { echo "KUBERNETES_VALUES must select authoritative identity/controller installation values" >&2; exit 2; }
	helm template enforcement-proxy deployments/helm/ioc-enforcement-proxy -f "$(KUBERNETES_VALUES)"

kubernetes-images minikube-images minikube-image-refs minikube-load minikube-deploy minikube-run minikube-status minikube-down: export KUBERNETES_IMAGES := $(if $(images),$(images),$(KUBERNETES_IMAGES))
kubernetes-images minikube-images minikube-run: export KUBERNETES_BUILD := $(build)
kubernetes-images minikube-images minikube-image-refs: export KUBERNETES_VALUES := $(KUBERNETES_VALUES)
.PHONY: minikube-image-refs
minikube-image-refs:
	bash scripts/deploy/minikube-enforcement-proxy.sh images

kubernetes-images minikube-images:
	bash scripts/deploy/minikube-enforcement-proxy.sh build

minikube-load:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh load

minikube-deploy:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh deploy

minikube-run:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh run

minikube-status:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh status

minikube-down:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh uninstall

# Installable setup helper. All package commands are owned here.
CLI_PYTHON ?= $(CURDIR)/cli/.venv/bin/python
.PHONY: cli-install cli-test cli-check cli-build cli-docs cli-docs-serve
cli-install:
	python3 -m venv cli/.venv
	"$(CLI_PYTHON)" -m pip install -e './cli[dev]'
cli-test:
	cd cli && PYTHONPATH=src "$(CLI_PYTHON)" -m unittest discover -s tests -v
cli-check: cli-test
	"$(CLI_PYTHON)" -m compileall -q cli/src/ioc_scaling
	git diff --check
cli-build:
	cd cli && "$(CLI_PYTHON)" -m build
	"$(CLI_PYTHON)" -m twine check cli/dist/*.whl cli/dist/*.tar.gz
cli-docs:
	"$(CLI_PYTHON)" cli/scripts/docs_content.py
	cd cli && "$(CLI_PYTHON)" -m zensical build --clean --strict
cli-docs-serve:
	"$(CLI_PYTHON)" cli/scripts/docs_content.py
	cd cli && "$(CLI_PYTHON)" -m zensical serve

# Public documentation portal (GitHub Pages). See portal/README.md.
PORTAL_PYTHON ?= $(CURDIR)/portal/.venv/bin/python
PORTAL_ADDR ?= 127.0.0.1:8000
.PHONY: portal-install portal portal-serve
portal-install:
	python3 -m venv portal/.venv
	"$(PORTAL_PYTHON)" -m pip install -r portal/requirements.txt
portal:
	cd portal && "$(PORTAL_PYTHON)" -m zensical build --clean --strict
portal-serve:
	cd portal && "$(PORTAL_PYTHON)" -m zensical serve --dev-addr "$(PORTAL_ADDR)"
