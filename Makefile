SHELL := /bin/sh
.DEFAULT_GOAL := build
BACKEND := backend
GO_VERSION ?= 1.25.9
MEDIATION_CORE_IMAGE ?= ioc-scaling-enforcement-mediation:$(if $(ENFORCEMENT_PROXY_MEDIATION_TAG),$(ENFORCEMENT_PROXY_MEDIATION_TAG),dev)
SIDECAR_IMAGE ?= ioc-enforcement-sidecar:$(if $(ENFORCEMENT_SIDECAR_TAG),$(ENFORCEMENT_SIDECAR_TAG),dev)
FRONTEND_IMAGE ?= ioc-enforcement-proxy-ui:$(if $(ENFORCEMENT_PROXY_UI_TAG),$(ENFORCEMENT_PROXY_UI_TAG),dev)
BUILD_SECRET := --secret id=github_token,env=GITHUB_TOKEN
MINIKUBE_PROFILE ?= minikube
KUBERNETES_NAMESPACE ?= ioc-enforcement
KUBERNETES_RELEASE ?= ep
KUBERNETES_VALUES ?=
KUBERNETES_ADAPTER ?= envoy
# Empty means the script's local defaults in deployments/local/minikube (plaintext, aligned with the CF stack).
KUBERNETES_ENVOY_CONFIG ?=
KUBERNETES_SIDECAR_SPEC ?=
KUBERNETES_SHADI_CONFIG ?=
KUBERNETES_PURGE ?= false
KUBERNETES_FORWARD ?= true

# Public demo interface.
name ?=
adapter ?= $(if $(ADAPTER),$(ADAPTER),$(if $(filter noa,$(name)),envoy,shadi))
ifneq ($(filter command line,$(origin adapter)),)
KUBERNETES_ADAPTER := $(adapter)
endif
kubernetes-images minikube-images minikube-image-refs minikube-load minikube-secrets minikube-deploy minikube-run minikube-status minikube-forward minikube-down helm-template: export KUBERNETES_ADAPTER := $(KUBERNETES_ADAPTER)
infra ?= docker
action ?= up
build ?= true
images ?=
bootstrap ?= yes
mas_id ?=
demo: export name := $(name)
demo: export adapter := $(adapter)
demo: export infra := $(infra)
demo: export action := $(action)
demo: export DEMO_BUILD := $(build)
demo: export DEMO_IMAGES := $(if $(images),$(images),$(DEMO_IMAGES))
demo: export DEMO_BOOTSTRAP := $(bootstrap)
demo: export DEMO_MAS_ID := $(mas_id)
.PHONY: demo demo-help help
demo:
	bash scripts/demos/demo.sh "$$name" "$$action" "$$adapter" "$$infra"
demo-help:
	bash scripts/demos/demo.sh --help
dev: export DEV_ADAPTER := $(adapter)
dev: export DEV_INFRA := $(infra)
dev: export DEV_BUILD := $(build)
dev: export DEV_IMAGES := $(if $(images),$(images),$(DEV_IMAGES))
dev: export action := $(action)
.PHONY: dev dev-help
dev:
	bash scripts/runtime/run-enforcement-proxy-runtime.sh "$$action"
dev-help:
	bash scripts/runtime/run-enforcement-proxy-runtime.sh --help
help: demo-help
	@echo "Runtime: make dev adapter=shadi|envoy action=up|doctor|config|build|status|logs|down images=local|pull build=true|false"
	@echo "Minikube: make minikube-run images=local|pull build=true|false | make minikube-image-refs"
	@echo "Development: make check | make build | make test | make docs-beads-check"
	@echo "Applications: make frontend-build frontend-test | make demo-test"
	@echo "Images: make docker-build-backend | make sidecar-build | make shadi-verifier-image | make shadi-host-image | make frontend-image"
	@echo "Deployment checks: make helm-lint helm-template"
	@echo "Qualification: make integration-test | make shadi-integration (requires Docker/private access)"

.PHONY: build test proto-generate proto-lint docker-build-backend sidecar-build docs-beads-check cf-stack-up cf-stack-down
.PHONY: frontend-build frontend-test frontend-image check lint python-test backend-test demo-unit-test require-build-token
.PHONY: frontend-generate shadi-tools shadi-test shadi-verifier-image
.PHONY: shadi-integration

shadi-integration:
	python3 scripts/integration/shadi_verifier_e2e.py

frontend-generate:
	docker build -f scripts/proto/docker/Dockerfile.buf -t ioc-enforcement-proxy-buf:dev .
	docker build -f scripts/proto/docker/Dockerfile.frontend -t ioc-enforcement-frontend-tools:dev .
	docker run --rm -v "$(CURDIR):/workspace" ioc-enforcement-frontend-tools:dev sh -c 'yarn install --immutable && yarn generate-bff'

shadi-tools:
	docker build -f deployments/docker/Dockerfile.shadi-tools -t ioc-enforcement-shadi-tools:dev .

# Cargo registry, checkouts and target directory: named volumes locally; CI passes host directories it caches.
SHADI_CACHE_MOUNTS ?= -v ioc-agentverifier-cargo:/usr/local/cargo/registry -v ioc-agentverifier-git:/usr/local/cargo/git -v ioc-enforcement-shadi-rust-target:/workspace/target

shadi-test: shadi-tools
	docker run --rm -v "$(CURDIR):/workspace" $(SHADI_CACHE_MOUNTS) ioc-enforcement-shadi-tools:dev sh -c 'cargo fmt --all --check && cargo test --locked --workspace && cargo clippy --locked --workspace --all-targets -- -D warnings'

frontend-build:
	cd frontend && yarn build

frontend-test:
	cd frontend && yarn lint:check && yarn e2e

frontend-image:
	docker build -f deployments/docker/Dockerfile.enforcement-proxy-frontend -t $(FRONTEND_IMAGE) frontend

build:
	cd $(BACKEND) && go build ./api/... ./internal/... ./pkg/... ./cmd/ioc-mediation-core ./cmd/ioc-shadi-verifier ./cmd/ioc-operator

backend-test:
	cd $(BACKEND) && go test ./...
python-test:
	python3 -m unittest discover -s tests
test: backend-test python-test
lint:
	@test -z "$$(find backend demos -name '*.go' -not -path '*/node_modules/*' -print0 | xargs -0 gofmt -l)" || { echo "Go files need gofmt"; exit 1; }
	cd $(BACKEND) && go vet ./...
	@find scripts -name '*.sh' -exec bash -n {} \;
check: lint build test docs-beads-check
require-build-token:
	@test -n "$$GITHUB_TOKEN" || { echo "export GITHUB_TOKEN with private CF module read access" >&2; exit 2; }

proto-generate:
	bash scripts/proto/proto-generate.sh

proto-lint:
	docker run --rm -v "$(CURDIR):/workspace" -w /workspace/backend/api/spec ioc-enforcement-proxy-buf:dev lint

docker-build-backend: require-build-token
	docker build $(BUILD_SECRET) --build-arg GO_VERSION=$(GO_VERSION) -f deployments/docker/Dockerfile.ioc-mediation-core -t $(MEDIATION_CORE_IMAGE) .

sidecar-build: require-build-token
	docker build $(BUILD_SECRET) --build-arg GO_VERSION=$(GO_VERSION) -f deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar -t $(SIDECAR_IMAGE) .

docs-beads-check:
	python3 scripts/docs/check_docs_beads_consistency.py

cf-stack-up:
	@test -d ../ioc-scale-cf-deployment || { echo "missing sibling checkout: ../ioc-scale-cf-deployment" >&2; exit 2; }
	@test -f ../ioc-scale-cf-deployment/.env || { echo "missing CF configuration: ../ioc-scale-cf-deployment/.env" >&2; exit 2; }
	docker compose --project-directory ../ioc-scale-cf-deployment -f ../ioc-scale-cf-deployment/docker-compose.yml up -d

cf-stack-down:
	@test -d ../ioc-scale-cf-deployment || { echo "missing sibling checkout: ../ioc-scale-cf-deployment" >&2; exit 2; }
	@test -f ../ioc-scale-cf-deployment/.env || { echo "missing CF configuration: ../ioc-scale-cf-deployment/.env" >&2; exit 2; }
	docker compose --project-directory ../ioc-scale-cf-deployment -f ../ioc-scale-cf-deployment/docker-compose.yml down

# The Go adapter authorizes senders; the reusable Rust host owns SLIM transport.
SHADI_VERIFIER_IMAGE ?= ioc-enforcement-shadi-verifier:$(if $(ENFORCEMENT_SHADI_TAG),$(ENFORCEMENT_SHADI_TAG),dev)
SHADI_HOST_IMAGE ?= ioc-enforcement-shadi-host:$(if $(ENFORCEMENT_SHADI_HOST_TAG),$(ENFORCEMENT_SHADI_HOST_TAG),dev)
.PHONY: shadi-verifier-image shadi-verifier-image-test shadi-host-image
shadi-verifier-image: require-build-token
	docker build $(BUILD_SECRET) --build-arg GO_VERSION=$(GO_VERSION) -f deployments/docker/Dockerfile.ioc-shadi-verifier -t $(SHADI_VERIFIER_IMAGE) .

shadi-verifier-image-test: require-build-token
	docker build $(BUILD_SECRET) --build-arg GO_VERSION=$(GO_VERSION) --target test -f deployments/docker/Dockerfile.ioc-shadi-verifier .

# The trusted host is Rust and needs no private-module credentials.
shadi-host-image:
	docker build -f deployments/docker/Dockerfile.ioc-shadi-host -t $(SHADI_HOST_IMAGE) .

# Requires Docker and private-module credentials; no required suite may skip.
.PHONY: integration-images integration-test integration-cf integration-services integration-envoy integration-shadi
integration-images:
	@test -n "$$GITHUB_TOKEN" || { echo "export GITHUB_TOKEN with private CF module read access" >&2; exit 2; }
	docker build --secret id=github_token,env=GITHUB_TOKEN -f deployments/docker/Dockerfile.enforcement-proxy-runtime-sidecar -t ioc-integration-sidecar:dev .

integration-test: integration-services integration-envoy integration-shadi

integration-services:
	python3 scripts/integration/run_integration.py all

integration-envoy:
	python3 scripts/integration/composed_envoy_e2e.py

integration-shadi:
	python3 scripts/integration/shadi_verifier_e2e.py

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

# Explicit Helm package. Rendering uses the secure example and a configured CF endpoint.
.PHONY: helm-lint helm-template kubernetes-images minikube-images minikube-image-refs minikube-load minikube-secrets minikube-deploy minikube-run minikube-status minikube-forward minikube-down
helm-lint:
	helm lint deployments/helm/ioc-enforcement-proxy \
		--set proxy.cfAddress=cf.example.org:443 \
		--set proxy.tlsSecret=workload-tls \
		--set-file proxy.envoyConfig=deployments/helm/ioc-enforcement-proxy/examples/envoy.yaml \
		--set-file proxy.sidecarSpec=deployments/helm/ioc-enforcement-proxy/examples/sidecar-spec.yaml
	helm lint deployments/helm/ioc-enforcement-proxy --set adapter=shadi \
		--set proxy.cfAddress=cf.example.org:443 --set shadi.tlsSecret=host-server \
		--set-file shadi.config=deployments/helm/ioc-enforcement-proxy/examples/shadi-hosts.json
	python3 -m unittest tests.deployments.test_kubernetes_chart

helm-template:
	@if [ "$$KUBERNETES_ADAPTER" = shadi ]; then \
	  helm template enforcement-proxy deployments/helm/ioc-enforcement-proxy --set adapter=shadi \
	    --set proxy.cfAddress=cf.example.org:443 --set shadi.tlsSecret=host-server \
	    --set-file shadi.config=deployments/helm/ioc-enforcement-proxy/examples/shadi-hosts.json; \
	else \
	  helm template enforcement-proxy deployments/helm/ioc-enforcement-proxy --set "adapter=$$KUBERNETES_ADAPTER" \
		--set proxy.cfAddress=cf.example.org:443 \
		--set proxy.tlsSecret=workload-tls \
		--set-file proxy.envoyConfig=deployments/helm/ioc-enforcement-proxy/examples/envoy.yaml \
		--set-file proxy.sidecarSpec=deployments/helm/ioc-enforcement-proxy/examples/sidecar-spec.yaml; \
	fi

kubernetes-images minikube-images minikube-image-refs minikube-load minikube-secrets minikube-deploy minikube-run minikube-status minikube-forward minikube-down: export KUBERNETES_IMAGES := $(if $(images),$(images),$(KUBERNETES_IMAGES))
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
	KUBERNETES_ENVOY_CONFIG="$(KUBERNETES_ENVOY_CONFIG)" \
	KUBERNETES_SIDECAR_SPEC="$(KUBERNETES_SIDECAR_SPEC)" \
	KUBERNETES_SHADI_CONFIG="$(KUBERNETES_SHADI_CONFIG)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
	KUBERNETES_FORWARD="$(KUBERNETES_FORWARD)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh load

minikube-secrets:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_ENVOY_CONFIG="$(KUBERNETES_ENVOY_CONFIG)" \
	KUBERNETES_SIDECAR_SPEC="$(KUBERNETES_SIDECAR_SPEC)" \
	KUBERNETES_SHADI_CONFIG="$(KUBERNETES_SHADI_CONFIG)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
	KUBERNETES_FORWARD="$(KUBERNETES_FORWARD)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh secrets

minikube-deploy:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_ENVOY_CONFIG="$(KUBERNETES_ENVOY_CONFIG)" \
	KUBERNETES_SIDECAR_SPEC="$(KUBERNETES_SIDECAR_SPEC)" \
	KUBERNETES_SHADI_CONFIG="$(KUBERNETES_SHADI_CONFIG)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
	KUBERNETES_FORWARD="$(KUBERNETES_FORWARD)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh deploy

minikube-run:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_ENVOY_CONFIG="$(KUBERNETES_ENVOY_CONFIG)" \
	KUBERNETES_SIDECAR_SPEC="$(KUBERNETES_SIDECAR_SPEC)" \
	KUBERNETES_SHADI_CONFIG="$(KUBERNETES_SHADI_CONFIG)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
	KUBERNETES_FORWARD="$(KUBERNETES_FORWARD)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh run

minikube-status:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_ENVOY_CONFIG="$(KUBERNETES_ENVOY_CONFIG)" \
	KUBERNETES_SIDECAR_SPEC="$(KUBERNETES_SIDECAR_SPEC)" \
	KUBERNETES_SHADI_CONFIG="$(KUBERNETES_SHADI_CONFIG)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
	KUBERNETES_FORWARD="$(KUBERNETES_FORWARD)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh status

minikube-forward:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_ENVOY_CONFIG="$(KUBERNETES_ENVOY_CONFIG)" \
	KUBERNETES_SIDECAR_SPEC="$(KUBERNETES_SIDECAR_SPEC)" \
	KUBERNETES_SHADI_CONFIG="$(KUBERNETES_SHADI_CONFIG)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
	KUBERNETES_FORWARD="$(KUBERNETES_FORWARD)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh forward

minikube-down:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_ENVOY_CONFIG="$(KUBERNETES_ENVOY_CONFIG)" \
	KUBERNETES_SIDECAR_SPEC="$(KUBERNETES_SIDECAR_SPEC)" \
	KUBERNETES_SHADI_CONFIG="$(KUBERNETES_SHADI_CONFIG)" \
	KUBERNETES_PURGE="$(KUBERNETES_PURGE)" \
	KUBERNETES_FORWARD="$(KUBERNETES_FORWARD)" \
		bash scripts/deploy/minikube-enforcement-proxy.sh uninstall
