SHELL := /bin/sh
BACKEND := backend
MINIKUBE_PROFILE ?= minikube
KUBERNETES_NAMESPACE ?= ioc-enforcement
KUBERNETES_RELEASE ?= ep
KUBERNETES_VALUES ?=
KUBERNETES_ENVOY_CONFIG ?= deployments/helm/ioc-enforcement-proxy/examples/envoy.yaml
KUBERNETES_SIDECAR_SPEC ?= deployments/helm/ioc-enforcement-proxy/examples/sidecar-spec.yaml

.PHONY: build test proto-generate proto-lint docker-build-backend sidecar-build docs-beads-check enforcement-proxy-runtime-up enforcement-proxy-runtime-down enforcement-proxy-runtime-config cf-stack-up cf-stack-down demo-sre-config demo-sre-build demo-sre-up demo-sre-verify demo-sre-cf-stop demo-sre-cf-start demo-sre-reset demo-sre-down demo-financial-config demo-financial-build demo-financial-up demo-financial-verify demo-financial-down
.PHONY: frontend-build frontend-test frontend-image
.PHONY: frontend-generate shadi-tools shadi-test shadi-verifier-image
.PHONY: shadi-integration demo-financial-request

shadi-integration:
	python3 scripts/integration/shadi_verifier_e2e.py

demo-financial-request:
	bash scripts/demo.sh financial request

frontend-generate:
	docker build -f scripts/proto/docker/Dockerfile.buf -t ioc-enforcement-proxy-buf:dev .
	docker build -f scripts/proto/docker/Dockerfile.frontend -t ioc-enforcement-frontend-tools:dev .
	docker run --rm -v "$(CURDIR):/workspace" ioc-enforcement-frontend-tools:dev sh -c 'yarn install --immutable && yarn generate-bff'

shadi-tools:
	docker build -f deployments/docker/Dockerfile.shadi-tools -t ioc-enforcement-shadi-tools:dev .

shadi-test: shadi-tools
	docker run --rm -v "$(CURDIR):/workspace" -v ioc-agentverifier-cargo:/usr/local/cargo/registry -v ioc-agentverifier-git:/usr/local/cargo/git -v ioc-enforcement-shadi-rust-target:/workspace/target ioc-enforcement-shadi-tools:dev sh -c 'cargo fmt --all --check && cargo test --locked --workspace && cargo clippy --locked --workspace --all-targets -- -D warnings'

shadi-verifier-image:
	@test -n "$$GITHUB_TOKEN" || { echo "export GITHUB_TOKEN with private CF module read access" >&2; exit 2; }
	docker build --secret id=github_token,env=GITHUB_TOKEN -f deployments/docker/Dockerfile.ioc-shadi-verifier -t ioc-enforcement-shadi-verifier:dev .

frontend-build:
	cd frontend && yarn build

frontend-test:
	cd frontend && yarn lint:check && yarn e2e

frontend-image:
	docker build -f deployments/docker/Dockerfile.enforcement-proxy-frontend -t ioc-enforcement-proxy-ui:dev frontend

build:
	cd $(BACKEND) && go build ./api/... ./internal/... ./pkg/... ./cmd/ioc-proxy-controller ./cmd/ioc-shadi-verifier

test:
	cd $(BACKEND) && go test ./...
	python3 scripts/test_dev_commands.py
	python3 scripts/test_demo_compose.py
	python3 -m unittest tests/test_ci_workflow.py tests/test_envoy_composition_e2e.py tests/test_prepare_helm_release.py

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

demo-sre-config:
	bash scripts/demo.sh sre config
demo-sre-build:
	bash scripts/demo.sh sre build
demo-sre-up:
	bash scripts/demo.sh sre up
demo-sre-verify:
	bash scripts/demo.sh sre verify
demo-sre-cf-stop:
	bash scripts/demo.sh sre cf-stop
demo-sre-cf-start:
	bash scripts/demo.sh sre cf-start
demo-sre-reset:
	bash scripts/demo.sh sre reset
demo-sre-down:
	bash scripts/demo.sh sre down

demo-financial-config:
	bash scripts/demo.sh financial config
demo-financial-build:
	bash scripts/demo.sh financial build
demo-financial-up:
	bash scripts/demo.sh financial up
demo-financial-verify:
	bash scripts/demo.sh financial verify
demo-financial-down:
	bash scripts/demo.sh financial down

.PHONY: demo-noa-config demo-noa-build demo-noa-up demo-noa-verify demo-noa-down demo-noa-cf-stop demo-noa-cf-start demo-noa-reset demo-noa-qualify
demo-noa-config demo-noa-build demo-noa-up demo-noa-verify demo-noa-down demo-noa-cf-stop demo-noa-cf-start demo-noa-reset:
	bash scripts/demo.sh noa $(@:demo-noa-%=%)
demo-noa-qualify:
	python3 demos/shadi/noa-trip-planner/verify.py

.PHONY: demo-noa-a2a-up demo-noa-a2a-down demo-noa-a2a-test demo-noa-a2a-qualify demo-noa-a2a-fail-closed
demo-noa-a2a-up:
	@test -f demos/shadi/noa-a2a/.local/credentials/verifier/config.json || echo "Sender credentials will be generated from the existing demo MAS volume."
	docker compose -f demos/shadi/noa-a2a/compose.yaml up -d --build --force-recreate
demo-noa-a2a-down:
	docker compose -f demos/shadi/noa-a2a/compose.yaml down
demo-noa-a2a-test:
	docker compose -f demos/shadi/noa-a2a/compose.yaml run --rm --no-deps --entrypoint /bin/sh noa -c 'uv pip install --python /app/bin/python pytest-asyncio && python -m pytest /sample/tests -q'
demo-noa-a2a-qualify:
	python3 demos/shadi/noa-a2a/verify.py
demo-noa-a2a-fail-closed:
	python3 demos/shadi/noa-a2a/verify_fail_closed.py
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
	python3 scripts/integration/shadi_verifier_e2e.py

integration-cf:
	python3 scripts/run_integration.py live-cf

# Fixture gates; neither target qualifies a semantic CE or network MLS.
.PHONY: demo-test demo-mcp-verify
demo-test:
	python3 -m unittest tests/test_noa_qualification.py tests/test_sender_qualification.py
	cd demos/shared/hostipc && go test ./...
	cd demos/shared/oxp && go test ./...
	cd demos/shared && go test ./...
	cd demos/shadi/agentbridge-sre/agent && go test ./...
	cd demos/shadi/noa-trip-planner/agent && go test ./...
	cd demos/shadi/financial-assistant/adapter && go test ./...
	cd demos/shadi/financial-assistant && PYTHONPATH=app python3 -m unittest discover -s app/tests
	cd demos/shadi/agentbridge-sre/ui && npm test && npm run build && npm run lint
	cd demos/shadi/noa-trip-planner/ui && npm test && npm run build && npm run lint
	cd demos/shadi/financial-assistant/app/chat-ui && npm test && npm run build && npm run lint
	python3 scripts/test_demo_compose.py

demo-mcp-verify:
	python3 scripts/run_integration.py mcp --output integration-results/demo-mcp

# Explicit Helm package. Rendering uses the secure example and a configured CF endpoint.
.PHONY: helm-lint helm-template kubernetes-images minikube-load minikube-deploy minikube-run
helm-lint:
	helm lint deployments/helm/ioc-enforcement-proxy \
		--set proxy.cfAddress=cf.example.org:443 \
		--set proxy.tlsSecret=workload-tls \
		--set-file proxy.envoyConfig=deployments/helm/ioc-enforcement-proxy/examples/envoy.yaml \
		--set-file proxy.sidecarSpec=deployments/helm/ioc-enforcement-proxy/examples/sidecar-spec.yaml
	python3 -m unittest tests/test_kubernetes_chart.py

helm-template:
	@helm template enforcement-proxy deployments/helm/ioc-enforcement-proxy \
		--set proxy.cfAddress=cf.example.org:443 \
		--set proxy.tlsSecret=workload-tls \
		--set-file proxy.envoyConfig=deployments/helm/ioc-enforcement-proxy/examples/envoy.yaml \
		--set-file proxy.sidecarSpec=deployments/helm/ioc-enforcement-proxy/examples/sidecar-spec.yaml

kubernetes-images:
	bash scripts/minikube-enforcement-proxy.sh build

minikube-load:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) bash scripts/minikube-enforcement-proxy.sh load

minikube-deploy:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_ENVOY_CONFIG="$(KUBERNETES_ENVOY_CONFIG)" \
	KUBERNETES_SIDECAR_SPEC="$(KUBERNETES_SIDECAR_SPEC)" \
		bash scripts/minikube-enforcement-proxy.sh deploy

minikube-run:
	MINIKUBE_PROFILE=$(MINIKUBE_PROFILE) \
	KUBERNETES_NAMESPACE=$(KUBERNETES_NAMESPACE) \
	KUBERNETES_RELEASE=$(KUBERNETES_RELEASE) \
	KUBERNETES_VALUES="$(KUBERNETES_VALUES)" \
	KUBERNETES_ENVOY_CONFIG="$(KUBERNETES_ENVOY_CONFIG)" \
	KUBERNETES_SIDECAR_SPEC="$(KUBERNETES_SIDECAR_SPEC)" \
		bash scripts/minikube-enforcement-proxy.sh run
