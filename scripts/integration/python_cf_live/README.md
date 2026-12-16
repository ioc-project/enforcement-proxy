<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Python, Compose and Kubernetes with a live Cognition Fabric

Run this opt-in test from the repository root on Docker Desktop. It requires
Docker Compose, local bind mounts and access to the pinned GHCR images in
[run.py](run.py). The driver uses Python 3.11+ and temporary installation
directories. The commands below use Python 3.12 and uv.

```sh
make python-runtime-images
docker build -t ioc-python-proof:dev - <<'DOCKERFILE'
FROM python:3.12-slim
RUN python -m pip install --no-cache-dir opentelemetry-sdk==1.45.0
DOCKERFILE
uv venv --python 3.12 .venv-proof
uv pip install --python .venv-proof/bin/python -e './cli[gateway]' \
    opentelemetry-sdk langgraph langchain-openai
.venv-proof/bin/python scripts/integration/python_cf_live/run.py \
    --image ioc-python-proof:dev --framework-python .venv-proof/bin/python
```

To include RADAR, use a separate ce-radar checkout with its observability
dependencies. Set `MAD` to the absolute path to its `mad_attack_env` directory.

```sh
(cd "$MAD" && uv sync --python 3.12 --frozen --no-dev --extra observability)
.venv-proof/bin/python scripts/integration/python_cf_live/run.py \
    --image ioc-python-proof:dev --framework-python .venv-proof/bin/python --mad "$MAD"
```

Omit `--framework-python` to skip [mixed.py](mixed.py). Omitting `--mad`
skips both RADAR scenarios. Keep Python assertions enabled.

## Results with the standard images

On 2026-12-16 the three runs below produced **42 CFN decisions** (34 allowed,
8 denied) and 42 matching proxy records. These runs use the existing sidecar
and Wasm installers with Envoy Contrib. No dedicated Python gateway image is
built or pulled. The test workload image contains only the example app and
its Python dependencies.

## Quickstart from outside the checkout

Install the package and its example dependencies into a fresh environment as
above. Then run

```sh
uv pip install --python .venv-proof/bin/python opentelemetry-distro
PATH="$PWD/.venv-proof/bin:$PATH" .venv-proof/bin/python \
    scripts/integration/python_cf_live/run.py --examples
```

[example_proof.py](example_proof.py) copies only the public example files to
each temporary app directory. It substitutes the test MAS, port and endpoint,
clears `PYTHONPATH` and invokes the installed CLI. It checks offline planning,
live readiness before and after `up`, idempotency, model call order, identity
and trace correlation, HTTP 403, and client key removal after `down`.
A blocked researcher must stop the flow before the supervisor runs.

| Scenario | Allow | Block | Trace on 2026-12-16 |
| --- | ---: | ---: | --- |
| Single Python agent | 1 | 0 | `ba7a4d0be93c664aa5939d2b2a3dcf18` |
| Plain Python | 2 | 0 | `a512dc93a8286e539fe9eae0a7690128` |
| LangChain | 2 | 0 | `f5a82f1237185969ffb924be5469b037` |
| LangGraph | 2 | 0 | `8961e6970ed4a89d12951ceb42ed9f26` |
| Mixed frameworks | 3 | 0 | `95b9e4ca91e540e58447e7e2413ff0bc` |
| Blocked researcher | 0 | 1 | `d475bf927cb7814efbea13a8372a391f` |

## Live Kubernetes qualification

Run separately on Docker Desktop with Minikube, kubectl and Go installed.
Build the gateway, the proof base image and the Python environment above.
The commands below create a disposable single-node cluster with its own
kubeconfig. Run them in a subshell from the repository root. The cluster
needs enough resources to run both applications and the CF containers on
the host. The Pods must resolve and reach `host.docker.internal`.

```sh
(
set -eu
work=$(mktemp -d)
export KUBECONFIG="$work/kubeconfig" PATH="$work:$PATH"
profile="ioc-kpy-$(openssl rand -hex 6)"
(cd backend && go build -o "$work/ioc-operator" ./cmd/ioc-operator)
mkdir "$work/image"
cp -R cli/src/ioc_proxy_cli "$work/image/"
cp scripts/integration/python_cf_live/activity.py "$work/image/"
docker build -t "$profile:proof" -f - "$work/image" <<'DOCKERFILE'
FROM ioc-python-proof:dev
COPY --chmod=755 ioc_proxy_cli /proof/ioc_proxy_cli
COPY --chmod=644 activity.py /proof/activity.py
DOCKERFILE
minikube start -p "$profile" --keep-context --driver=docker --container-runtime=docker \
    --kubernetes-version=v1.35.1 --cpus=3 --memory=3200
trap 'minikube delete -p "$profile"' EXIT
docker save envoyproxy/envoy:contrib-v1.38.0 ioc-enforcement-sidecar:dev \
    ioc-enforcement-traceparent:dev "$profile:proof" | docker exec -i "$profile" docker load
.venv-proof/bin/python scripts/integration/python_cf_live/run.py \
    --minikube-profile "$profile" --image "$profile:proof"
)
```

The [Minikube test](kube_proof.py) requires a single context and a matching
node name with the `ioc-kpy-` prefix. It creates a fresh namespace, validates
both application Deployments with a server dry run, then creates them.
The sidecar and Wasm installers populate read-only mounts for stock Envoy Contrib.
A single `ioc.yaml` declares the two workloads and their logical agents.
The CLI invokes the local operator to add a native Envoy gateway sidecar
per Pod. The test checks readiness, zero restarts, credential membership,
repeat `up` and the exact CFN and proxy audit pairs for each Pod's trace.
It waits for the reverse rollout after `down`, checks the original Deployment
UIDs and Pod templates and deletes the test namespace. CF management, CFN,
PostgreSQL and Demo CE run in a separate Docker Compose project on the host.
This scenario uses plain Python with local model and MCP replies.

### Kubernetes results on 2026-12-16

The stock Envoy and installer configuration passed on Minikube 1.38.1,
Kubernetes 1.35.1 and Docker Desktop on Apple Silicon. Six CFN decisions
matched six proxy records. The test checked the source identity against
the originating Pod's trace for every decision. Live gateway diagnostics
passed on both Deployments.

| Deployment | Allowed | Blocked | Final trace |
| --- | --- | --- | --- |
| shared | one → two, two → three, three → tools, one → model | one → three | `9180221834a34f33981dd3d53fb17e22` |
| worker | None | denied → model | `c5276334ce04846ba3d323b9c2404e2a` |

The blocked function did not run. The blocked model request returned HTTP
403. The fixtures received only the allowed model and MCP requests.
Both Pods were ready with zero restarts. Repeating `up` produced no patches,
and `down` restored both original templates on the same Deployment UIDs.

## Host and Compose scope

The driver starts isolated CF management, CFN, PostgreSQL and the official
Demo CE with identity rules. It registers a MAS and binds the resulting IDs
in each installation's single onboarding YAML. It repeats `up` for both
installations, runs the clients and checks CFN and proxy audit readback before
teardown. The Compose application has three agents in one service and the
denied agent in a second service. Each service has a separate gateway.

Client calls use mTLS. Envoy handles external requests. The gateway checks
selected internal calls before execution. The test uses CF development mode,
loopback host ports and plaintext CF transport. Model and HTTP MCP replies
come from deterministic local fixtures. No provider credentials, production
CE, content policy, SCOPE service or Kubernetes cluster are required.
The test removes its projects and temporary database on exit. Images remain
available for reuse.

[RADAR](radar.py) runs the real DebateRunner and Observe SDK with a synthetic
three-seat question. The test binds the OpenAI client factory and both
`run_as_agent` and `elicit_decision` in the test process. Opening and closing
ballots bypass the first hook in the tested revision. A deployment needs
equivalent bindings. The test compares the exported OTLP `openai.chat` spans
from its local receiver with the persisted audit activity IDs. It does not
modify RADAR or exercise a remote telemetry backend.

## Host and Compose results on 2026-12-16

Docker Desktop on Apple Silicon, ce-radar
`84336ea610576c0199692d049b5d5ca2fc53addf`, Observe SDK 1.1.3.

| Scenario | Allow | Block | Trace IDs |
| --- | ---: | ---: | --- |
| Host Python | 4 | 2 | `106a05072a4c1748b2c2859db63293b0` |
| LangGraph → LangChain → Python → ChatOpenAI | 3 | 0 | `08ef859f82e8f1f0d58ea79ebc0bbae8` |
| RADAR debate | 9 | 0 | `64ac5b9b11b38f71e0e215178edf1628` |
| RADAR opening ballot denied (HTTP 403) | 0 | 1 | `9eceef8d7e5843f952ca17f4e4744522` |
| Two Compose services | 4 | 2 | `a4bf4a761b395b4ba5af0fd7a3dfd976`, `b4ec34167a8161ecd063ccf96a60d30e` |

Each of 25 CFN decisions invoked the CE and matched exactly one proxy
record by MAS, source, destination, trace and span. All five denials
reported no upstream invocation. The test checks executed functions and
the exact list of model and MCP requests reaching the fixtures. Trace IDs
identify this run only. Each repeat creates new IDs and a fresh database.

The CF protocol enum has no Python value. The client sends `UNSPECIFIED`
for an internal handoff. This CFN build recorded `a2a` while the proxy
recorded `python`. Correlate by identity and activity. This test only
establishes identity-based enforcement for these calls.
