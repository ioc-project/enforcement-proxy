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

The host and Compose run also tests recovery. It discards the response
after a real `docker create` and checks cleanup of the incomplete receipt.
It then discards the response to the Compose application health wait and
checks that both applications and both gateways keep their original IDs
across retries. Only the responses are simulated.

## Live acceptance matrix (phases 7.1–7.3)

These are opt-in test tools. The CLI does not download, install or start a
model or an MCP server. The compact example uses the application's existing
endpoints. [See the CLI contract](../../../cli/README.md#use-just-the-agent-names).

Activate the Python 3.12 proof environment from above. Install the optional
test dependencies, build the workload and OpenShell test images and use a
fresh directory for each campaign. Run each profile sequentially from the
repository root. The examples require a local, unauthenticated
OpenAI-compatible endpoint on loopback, a model already served there and
Node 24 or later. Use synthetic inputs. Set `MODEL_PORT` and `MODEL_NAME`
to the local port and model identifier. Set `MAD` as described above.

```sh
. .venv-proof/bin/activate
uv pip install opentelemetry-distro langchain 'mcp==2.3.0'
work=$(mktemp -d)
npm install --prefix "$work" --ignore-scripts @modelcontextprotocol/server-filesystem@2.4.3
export PATH="$work/node_modules/.bin:$PATH"
out="$work/results"
make integration-onboarding ONBOARDING_ARGS="examples --output $out --model-port $MODEL_PORT --model $MODEL_NAME"
make integration-onboarding ONBOARDING_ARGS="workloads --output $out --mad $MAD --image ioc-python-proof:dev"
make integration-controller-image integration-openshell-image
make integration-onboarding ONBOARDING_ARGS="openshell --output $out"
```

For the fourth profile, follow the disposable Minikube instructions below.
Copy both `activity.py` and `isolation.py` into the image context. Include
both in the Dockerfile's final COPY instruction. Inside the subshell after
image loading, replace the invocation of `run.py` with the following command.

```sh
make integration-onboarding ONBOARDING_ARGS="kubernetes --output $out --minikube-profile $profile --image $profile:proof"
```

After all four profiles succeed, generate `matrix.json` and `matrix.md`.

```sh
make integration-onboarding ONBOARDING_ARGS="report --output $out"
```

Each profile writes trace IDs and decision counts after its teardown checks.
The report rejects incomplete profiles and unexpected counts. It covers the
eleven scenarios and eight criteria below. A scope probe runs overlapping
tasks against each shared process's manifest, checks restoration on cancellation
and exceptions, and verifies rejection of an unknown key. The 10, 50 and 100
task host batches additionally correlate every concurrent request with both
audit records. The single-agent, dedicated-service and native sandbox cases
have no shared-process agent concurrency. OpenShell rejects conflicting
ownership before enrollment. Its scope remains one identity per sandbox.

The examples repeat every installed workflow with a blocked caller. The
test-only loopback bridge counts requests and bounds local completions to 12
tokens. For MCP it forwards buffered HTTP tool requests through the Python SDK
to the official filesystem server over stdio, scoped to one scratch directory.
The permitted read must return a random marker. The denied write must produce
HTTP 403, leave the marker unchanged and never reach the bridge. Demo CE
selects by caller and destination, so this tests two identities. Tool-name
policy is outside this check. RADAR, workload and native scenarios keep controlled
receivers for deterministic checks. All profiles run the real CF services,
PostgreSQL and Demo CE. They inspect the external MAS after retirement.

The host profile also pauses only its disposable CFN, confirms failure without
a model invocation, resumes CFN and verifies recovery after replacing the
gateway. This outage probe is separate from the paired CE decisions.
Hybrid here means shared and dedicated services in one Compose deployment.

### Acceptance results on 2026-12-16

| Scenario | ALLOW | BLOCK |
| --- | ---: | ---: |
| Single Python agent | 1 | 1 |
| Plain Python in one process | 2 | 1 |
| LangChain | 2 | 1 |
| LangGraph | 2 | 1 |
| Mixed process | 4 | 1 |
| RADAR DebateRunner and Observe | 9 | 1 |
| Compose, four agents sharing one service | 4 | 2 |
| Compose, four dedicated services | 3 | 1 |
| Kubernetes, shared Pod and dedicated worker | 4 | 2 |
| Hybrid Compose, shared service and dedicated worker | 4 | 2 |
| Native OpenShell v2 on Docker Compose | 2 | 1 |
| Supporting checks for compact lookup, host, handoffs, restart and concurrent batches | 136 | 44 |
| **Total** | **173** | **58** |

The mixed denial run allowed the analyst before blocking the researcher.
All 231 decisions matched proxy authorizations. The installed example and
compact runs used local Qwen2.5 0.5B inference and the compact run used the
official filesystem server. The standalone wheel repeated the compact flow,
rejected a missing MAS without creation and registered only after explicit
opt-in. Its repeat decisions are excluded from the table. The temporary
Kubernetes cluster used Minikube and Kubernetes v1.35.1.

## Results with the standard images

On 2026-12-16 the three runs below produced **42 CFN decisions** (34 allowed,
8 denied) and 42 matching proxy records. All three runs used the shared
`ioc-proxy-entrypoint cooperative` command from the existing sidecar installer,
stock Envoy Contrib and the standard Wasm installer. The runtime requires no
Python-specific executable or image. The test workload image contains only the example app and
its Python dependencies.

### Onboarding coverage by phase

| Phase | What the checks exercise |
| --- | --- |
| 0 · Instrumentation | RADAR DebateRunner and Observe spans, mixed application and concurrent calls |
| 1 · One YAML | Installed CLI, offline planning, explicit environment settings and scoped lifecycle |
| 2 · Identities | Repeat registration, existing MAS IDs, multiple logical agents per workload and certificate mapping |
| 3 · Local runtime | Model and MCP requests through Envoy, denied requests stopped before upstream and audit readback |
| 4 · Frameworks | Plain Python, LangChain and LangGraph in one process, nested calls, allowed and denied internal calls |
| 5 · Workloads | Two Compose services and two Kubernetes Deployments, repeated startup and restoration |
| 6 · User workflow | Public examples outside the checkout, offline and live diagnostics and credential cleanup |

The runs below exercise cooperative Python workloads. They do not qualify
a mixed Compose and Kubernetes deployment. See the separate
[native OpenShell v2 results](../openshell/README.md).
The [CLI guide](../../../cli/README.md#quickstart-for-an-existing-python-application)
describes the application hooks and trust boundary.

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
| Single Python agent | 1 | 0 | `dee59c908a0867440145bb2a7d0b9e7f` |
| Plain Python | 2 | 0 | `0a16496b383abd33b7cd8cf6f929bdcc` |
| LangChain | 2 | 0 | `f366587ad70b796abfd289124da385a1` |
| LangGraph | 2 | 0 | `664cef8fe6fc8facbd87e4cce668aeef` |
| Mixed frameworks | 3 | 0 | `2e860b7f59192211f6473ceb4171fb97` |
| Blocked researcher | 0 | 1 | `4d08211fcde6f0e86ea55c5fc42636d7` |

### Additional denial checks on 2026-12-16

A separate run of the installed examples applied the deny policy to the
single agent or the researcher. These supplemental cases used a temporary
variation of the test driver. The matrix now automates all these cases.
Each denial returned HTTP 403 with no request to the model for that span.
In the mixed graph the analyst finished before the researcher was blocked.
All five decisions matched proxy records.

| Scenario | Allow | Block | Trace |
| --- | ---: | ---: | --- |
| Single Python agent | 0 | 1 | `0195159331946994605da416fb980ed1` |
| LangChain | 0 | 1 | `a616cc0a8612a203eb11e2eaa98dfd91` |
| LangGraph | 0 | 1 | `d93813f5901b9ab1c39c39102c7da49a` |
| Mixed frameworks | 1 | 1 | `d43c364d446c7c00d40c8d6966b76c4c` |

## Live Kubernetes qualification

Run separately on Docker Desktop with Minikube, kubectl and Go installed.
Build the runtime images, the proof base image and the Python environment above.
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
| shared | one → two, two → three, three → tools, one → model | one → three | `40e72340a35e3313fb0e4351e0b6c210` |
| worker | None | denied → model | `c2c2d6f7efe10fa5917b7801c84738d0` |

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
| Host Python | 4 | 2 | `6d289531c57a964a183a5c8a32d658f9` |
| LangGraph → LangChain → Python → ChatOpenAI | 3 | 0 | `57d5e66ee62bfa78db95288a47aba9e6` |
| RADAR debate | 9 | 0 | `950acabfc9a399850cfd2f0812bd1dcc` |
| RADAR opening ballot denied (HTTP 403) | 0 | 1 | `9fa4f5587d440520efd6c5e3190d154c` |
| Two Compose services | 4 | 2 | `80b0ec73613ab3a3380e9d83b7b5324d`, `8c292488fc00748494fbf26d7e2f2da7` |

Each of 25 CFN decisions invoked the CE and matched exactly one proxy
record by MAS, source, destination, trace and span. All five denials
reported no upstream invocation. The test checks executed functions and
the exact list of model and MCP requests reaching the fixtures. Trace IDs
identify this run only. Each repeat creates new IDs and a fresh database.

The CF protocol enum has no Python value. The client sends `UNSPECIFIED`
for an internal handoff. This CFN build recorded `a2a` while the proxy
recorded `python`. Correlate by identity and activity. This test only
establishes identity-based enforcement for these calls.
