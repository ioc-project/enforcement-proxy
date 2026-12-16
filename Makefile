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
	@echo "Images: make sidecar-build | make openshell-middleware-image"
	@echo "Deployment checks: make helm-lint helm-template"
	@echo "Qualification: make integration-test (requires Docker)"

.PHONY: build test proto-generate proto-lint sidecar-build docs-beads-check cf-stack-up cf-stack-down
.PHONY: check lint python-test backend-test demo-unit-test license-headers
build:
	cd $(BACKEND) && go build ./api/... ./internal/... ./pkg/... ./cmd/ioc-openshell-middleware ./cmd/ioc-operator ./cmd/ioc-node-guard ./cmd/ioc-proxy-entrypoint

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

OPENSHELL_MIDDLEWARE_IMAGE ?= ioc-enforcement-openshell-middleware:$(if $(ENFORCEMENT_OPENSHELL_TAG),$(ENFORCEMENT_OPENSHELL_TAG),dev)
.PHONY: openshell-middleware-image openshell-middleware-image-test
openshell-middleware-image:
	docker build --build-arg GO_VERSION=$(GO_VERSION) -f deployments/docker/Dockerfile.ioc-openshell-middleware -t $(OPENSHELL_MIDDLEWARE_IMAGE) .

openshell-middleware-image-test:
	docker build --build-arg GO_VERSION=$(GO_VERSION) --target test -f deployments/docker/Dockerfile.ioc-openshell-middleware .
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
.PHONY: integration-images integration-test integration-cf integration-services integration-envoy integration-controller-image
integration-images:
	docker build -f deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar -t ioc-integration-sidecar:dev .

integration-test: integration-services integration-envoy integration-openshell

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

COMPOSED_SIDECAR_IMAGE ?= ioc-composed-sidecar:integration
COMPOSED_ENVOY_IMAGE ?= envoyproxy/envoy:contrib-v1.38.0

integration-envoy:
	python3 scripts/integration/composed_envoy_e2e.py$(if $(filter 1,$(INTEGRATION_IMAGES_PREBUILT)), --skip-build)
	$(MAKE) integration-response SIDECAR_IMAGE="$(COMPOSED_SIDECAR_IMAGE)" ENVOY_RUNTIME_IMAGE="$(COMPOSED_ENVOY_IMAGE)"
	$(MAKE) integration-controller-image
	CONTROLLER_APPLICATION_IMAGE=$(CONTROLLER_APPLICATION_IMAGE) CONTROLLER_OPERATOR_DOCKER_IMAGE=$(CONTROLLER_OPERATOR_DOCKER_IMAGE) python3 scripts/integration/canonical_controller_e2e.py --adapter envoy
	CONTROLLER_APPLICATION_IMAGE=$(CONTROLLER_APPLICATION_IMAGE) CONTROLLER_OPERATOR_DOCKER_IMAGE=$(CONTROLLER_OPERATOR_DOCKER_IMAGE) python3 scripts/integration/canonical_mcp_e2e.py --adapter envoy

# Native Envoy barrier and direct HTTP 103 fixture control.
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

# Native OpenShell qualification uses isolated Docker resources and protocol fixtures.
OPENSHELL_APPLICATION_IMAGE ?= ioc-openshell-application:integration
OPENSHELL_INTEGRATION_MIDDLEWARE_IMAGE ?= ioc-enforcement-openshell-middleware:integration
# Opt in explicitly. A profile never targets a cluster by default.
.PHONY: integration-onboarding
integration-onboarding:
	python3 scripts/integration/python_cf_live/matrix.py $(ONBOARDING_ARGS)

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
	python3 scripts/demos/sync_application_assets.py --check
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
	"$(CLI_PYTHON)" -m compileall -q cli/src/ioc_proxy_cli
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

ENVOY_CONTRIB ?= envoyproxy/envoy:contrib-v1.38.0
TRACEPARENT_WASM_IMAGE ?= ioc-enforcement-traceparent:dev
.PHONY: python-runtime-images
python-runtime-images: sidecar-build
	docker pull envoyproxy/envoy:contrib-v1.38.0@sha256:d10a4a7fe1887aa73ccf4e03e23c62fb59c5c4b8d040fe2287cb055469435b7c
	docker tag envoyproxy/envoy@sha256:d10a4a7fe1887aa73ccf4e03e23c62fb59c5c4b8d040fe2287cb055469435b7c $(ENVOY_CONTRIB)
	docker pull ghcr.io/ioc-project/ioc-wasm@sha256:549e6aea8b81ca2f07ff3bb81efd0c5cd795a4b2670b84de254437205fdde9bf
	docker tag ghcr.io/ioc-project/ioc-wasm@sha256:549e6aea8b81ca2f07ff3bb81efd0c5cd795a4b2670b84de254437205fdde9bf $(TRACEPARENT_WASM_IMAGE)
