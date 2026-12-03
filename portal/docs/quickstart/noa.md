<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# NOA demo quick start

NOA is a published A2A trip-planner multi-agent system: a `noa` caller, a
`noa-moderator`, three specialists and a native MCP server, instrumented with the AGNTCY
Observe SDK. The demo runs it against real CF, CFN, SCOPE and the CF
[Demo CE](https://github.com/ioc-project/cognition-fabric/tree/main/samples/demo-ce), then
enrolls it with the flavor you choose. One canonical MAS, one identity artifact and one CE
policy are shared by every flavor, so you can switch without re-registering anything.

**What you will see:** ordinary trip planning is allowed; a delegation, tool call or model
request carrying sensitive data (card numbers, passport numbers, credential assignments)
on a governed path is blocked by a CF decision before it reaches its destination; and with CF
stopped, governed calls fail closed.

The [coverage table](#coverage-in-this-demo) matters: Docker SHADi governs A2A and
experimental native MCP, not LLM calls. Native Kubernetes SHADi has a separate provider
mediator. Neither profile adds an external receiver authorization gate.

## 1. Prerequisites

=== "Docker Compose"

    - Docker with Compose v2, GNU Make, Git and Python 3.
    - A [`cognition-fabric`](https://github.com/ioc-project/cognition-fabric) checkout **next
      to** this repository, at a revision that includes CF #139 (merged 2026-11-26).
      `DEMO_CFN_DEPLOYMENT_ROOT` overrides its location.
    - An OpenAI-compatible model gateway: `AI_GATEWAY_BASE_URL` and `AI_GATEWAY_API_KEY`.
    - Pull access to the NOA application image named by `DEMO_MAS_IMAGE` in the demo `.env`.
    - Free local ports `18090` (NOA UI), `18095` (NOA API), `9000` and `9001` (CF management and UI).
    - For OpenShell: a compatible Linux Docker kernel with Landlock support. Docker
      Desktop alone is not proof of compatibility; do not weaken sandbox admission
      when the native qualification fails.

=== "Minikube"

    - Docker, Helm, kubectl, Minikube, `crane`, Python 3 and GHCR access.
    - Go 1.26.11 for local application builds; amd64 images need emulation on ARM hosts.
    - An OpenAI-compatible model gateway: `AI_GATEWAY_BASE_URL`, `AI_GATEWAY_API_KEY` and
      `NOA_LLM_MODEL`.
    - The chart deploys the NOA application, demo CE, CFN, management UI and SCOPE itself.
    - For OpenShell: a compatible containerd profile with Strict supplementary-group
      support and enforced Calico NetworkPolicy.

## 2. Get the code

```sh
git clone https://github.com/ioc-project/cognition-fabric.git
git clone https://github.com/ioc-project/enforcement-proxy.git
cd enforcement-proxy
python3 -m venv .venv
. .venv/bin/activate
export PYTHON="$PWD/.venv/bin/python"
```

Run the following commands from this repository root, in that activated environment.
Re-activate it in a new terminal. This keeps demo dependencies out of the system Python
(including externally managed Homebrew installations).

## 3. Configure

=== "Docker Compose"

    ```sh
    cp ../cognition-fabric/.env.example ../cognition-fabric/.env
    # In ../cognition-fabric/.env: set AI_GATEWAY_BASE_URL and AI_GATEWAY_API_KEY,
    # and add CACHE_ENABLED=false so repeated requests receive fresh evidence.

    "$PYTHON" -m pip install -r demos/docker-compose/noa/requirements.txt
    cp demos/docker-compose/noa/.env.example demos/docker-compose/noa/.env
    chmod 600 demos/docker-compose/noa/.env
    ```

    The demo `.env` holds the installation policy: `CF_ENFORCEMENT_ADDRESS`,
    `CF_ENFORCEMENT_TIMEOUT=2s`, `ENFORCEMENT_FAILURE_POSTURE=fail_closed`, capture and
    queue limits. The launcher validates `cf-contract.json` against the rendered CF
    services before it starts anything.

=== "Minikube"

    ```sh
    "$PYTHON" -m pip install -r demos/mini-kube/noa/requirements.txt
    # With Go 1.26.11 available, populate the cache used by the offline build:
    (cd backend && go mod download)
    cp demos/mini-kube/noa/config/.env.sample demos/mini-kube/noa/config/.env
    chmod 600 demos/mini-kube/noa/config/.env
    # Set AI_GATEWAY_BASE_URL, AI_GATEWAY_API_KEY and NOA_LLM_MODEL in that file.
    ```

    Use an isolated profile with `NOA_K8S_PROFILE=ioc-noa-<name>` and its own `KUBECONFIG`
    if you already run Minikube; startup preserves your active kubectl context.

    Native builds run without network access and mount the Go module cache read-only.
    Envoy ABI qualification also needs that populated cache when `images=pull` is used.
    If `NOA_K8S_GO_MODULE_CACHE` is set, also
    `export GOMODCACHE="$NOA_K8S_GO_MODULE_CACHE"` before `go mod download` and the
    demo commands, so local builds and ABI qualification use the same populated cache.

    **Envoy and SHADi require node-guard preparation before `up`.** Follow the
    [native preparation steps](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/mini-kube/noa/README.md#prepare-the-native-node-guard-envoyshadi)
    to start the cluster, create its signing Secret, and set
    `NOA_K8S_NODE_GUARD_PUBLIC_KEY`, `NOA_K8S_NODE_GUARD_SIGNING_SECRET`,
    `NOA_K8S_NODE_GUARD_CONFLIST` and `NOA_K8S_NODE_GUARD_DNS_IPS` in the same `.env`.
    These are administrator-owned inputs, not generated by `doctor`. A successful
    `doctor` does not qualify the cluster, node guard or proxy ABI. OpenShell uses
    its own sandbox boundary and does not require this node guard.

## 4. Run

Pick the flavor. `doctor` validates inputs without printing secrets; `up` (the default
action) starts the platform, provisions the demo MAS and CE once, and enrolls the
workloads; `verify` runs the acceptance drivers.

=== "Sidecar (Envoy)"

    ```sh
    make demo name=noa adapter=envoy infra=docker action=doctor
    make demo name=noa adapter=envoy infra=docker
    make demo name=noa adapter=envoy infra=docker action=verify
    ```

    For Kubernetes, use `infra=mini-kube` with the same actions.

=== "OpenShell"

    ```sh
    make demo name=noa adapter=openshell infra=docker action=doctor
    make demo name=noa adapter=openshell infra=docker
    make demo name=noa adapter=openshell infra=docker action=status
    ```

    Startup and `status` are not E2E verification. **On both Docker and Kubernetes**,
    full OpenShell verification needs an independent model receiver counter
    (`NOA_OPENSHELL_LLM_RECEIPT_URL`) and explicit outage-test consent:

    ```sh
    NOA_OPENSHELL_ALLOW_OUTAGE_TESTS=true \
      NOA_OPENSHELL_LLM_RECEIPT_URL=http://127.0.0.1:19445/ \
      make demo name=noa adapter=openshell infra=docker action=verify
    ```

    This assumes you first configured the model path through the
    [receiver fixture](https://github.com/ioc-project/enforcement-proxy/blob/main/tests/integration/fixtures/llm_receipt.py)
    forwarding to your real HTTPS provider. The counter must observe the actual
    configured destination, not an unrelated service. Restore the normal model URL
    afterward. See the [full verification guide](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/docker-compose/noa/openshell/README.md#verification).
    The suite temporarily interrupts shared CF and the owned middleware; coordinate
    it with other users of that stack.

    For Kubernetes use `infra=mini-kube`; `mcp-verify` runs the focused MCP checks
    without a model receiver or outage opt-in, but does not qualify the full profile.

=== "SHADi / AgentBridge"

    ```sh
    make demo name=noa adapter=shadi infra=docker action=doctor
    make demo name=noa adapter=shadi infra=docker
    make demo name=noa adapter=shadi infra=docker action=verify
    # Optional focused native MCP check:
    make demo name=noa adapter=shadi infra=docker action=mcp-verify
    ```

    This experimental profile uses upstream SHADi for A2A and a pinned, unmerged
    `slim-mcp-rust` fork for native MCP. Both host implementations are in this
    repository's `main`; no separate branch checkout is needed. See the
    [flavor page](../flavors/shadi.md) for dependency pins and limits.

    `verify` checks sender decisions and linked replies, independent execution evidence,
    MCP allow/block cases and fail-closed behavior. It temporarily interrupts CFN/SCOPE
    and the managed verifier; coordinate with other users of the stack. Docker LLM
    execution remains outside enforcement coverage.

    For Kubernetes use `infra=mini-kube` with `doctor`, `up` and `verify` after
    native node-guard preparation. SHADi's native `verify` includes MCP checks;
    the standalone native `mcp-verify` action currently supports only OpenShell.
    The native profile adds application isolation and a separate provider mediator;
    Docker results do not qualify that boundary. Follow the
    [native guide](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/mini-kube/noa/README.md)
    and inspect the verification evidence for the deployed revision.

Useful options: `images=pull` uses published enforcement images instead of building them,
`build=false` reuses images you already built, and `make demo-help` lists every action.

## 5. Try it

Docker publishes these ports during startup. **Minikube `up` does not open local
ports or run acceptance tests.** After `up`, keep this command running in a separate
terminal with the same `PYTHON`, `NOA_K8S_PROFILE` and `KUBECONFIG` settings:

```sh
make demo name=noa adapter=envoy infra=mini-kube action=port-forward
```

Use `adapter=openshell` or `adapter=shadi` when that is the selected flavor. Ctrl-C stops only the
port-forwards, not the workloads. The native `run` action combines startup,
verification and port-forwarding; explicit `up`, `verify` and `port-forward` keep
those stages separate.

| Open | URL |
|---|---|
| NOA trip planner UI | <http://localhost:18090> |
| CFN management UI | <http://localhost:9001> |

1. Ask NOA to plan a trip. The moderator delegates to the specialists, calls the MCP tool
   and the model; each governed call is allowed by CF.
2. Ask again with a card or passport number in the request. When that content is
   delegated, sent to the tool or sent to the model on a governed path, the demo CE's content rule returns
   **block** and the call never reaches its destination.
3. Inspect the decisions in CFN using the canonical MAS, source and destination IDs.
   SHADi's authorization record carries the decision; its linked host observation
   reports application/reply evidence separately.

`verify` automates this. For Envoy it checks the UI-to-moderator flow, delegation to all
three specialists, real MCP and model execution and native telemetry; a sensitive
delegation blocked with no specialist execution; a neutral allowed control; specialist
non-execution during CFN/SCOPE outages; and five MCP and model allow/block cases.
Evidence is written to `integration-results/noa/<run>/evidence.json`.

Inspect reported skips as well as the exit code. The upstream model can refuse a
sensitive prompt before delegating it; that does **not** demonstrate a proxy block.
The Docker Envoy driver reports that delegation case as skipped if every candidate
is refused. Use the independent execution/audit assertions and model/MCP cases,
and record the exact model used for qualification (the demo default is `azure/gpt-4o`).
Native Kubernetes evidence is stored separately under `integration-results/noa-mini-kube-*`.

## 6. Switch flavors or bring your own MAS

```sh
# Same MAS, same IDs, different enforcement point. Build the new flavor first.
make demo name=noa adapter=openshell infra=docker
make demo name=noa adapter=openshell infra=docker action=verify
# Reuse Envoy images only if already built/acquired for this checkout.
make demo name=noa adapter=envoy infra=docker build=false
```

`build=false` is a reuse option, not first-time setup: building Envoy does not build
the OpenShell or SHADi image sets. Use `adapter=shadi` to switch to the experimental
sender hosts with the same identities. Rebuild after relevant source changes.
For Kubernetes, keep `infra=mini-kube` on every command and use a profile compatible
with the selected adapters; omitting `infra` selects Docker, not your active Kubernetes demo.
The OpenShell verification prerequisites described above still apply after switching.

To enroll an MAS you already registered in CFN, start without provisioning and attach its
complete canonical identity artifact
([schema](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/compose/enforcement-proxy-runtime/identities.yaml.sample)):

```sh
make demo name=noa adapter=envoy bootstrap=no
make demo name=noa adapter=envoy action=register-ce identity=/absolute/noa-identities.yaml
# Associate the demo CE with this exact MAS in the CFN UI, then:
make demo name=noa adapter=envoy action=attach identity=/absolute/noa-identities.yaml
```

## 7. Clean up

```sh
make demo name=noa adapter=envoy infra=docker action=down
```

Use the adapter that is currently selected. `down` retires the enrollment and stops NOA
workloads; CF/SCOPE services, databases and volumes are retained. No command prunes
unrelated Docker objects.

## Coverage in this demo

| Flavor | Governed | Not governed |
|---|---|---|
| Sidecar (Envoy) | Outbound A2A, MCP and model calls | UI-to-caller HTTP ingress |
| OpenShell | Selected HTTP/1.x A2A sends, MCP `tools/call` and model requests from five sandboxes (moderator, three specialists, MCP server) | Browser ingress; `noa` is routing-only |
| SHADi / AgentBridge (experimental) | A2A sender authorization and experimental native MCP `tools/call`; native Kubernetes also has a separate provider mediator | External receiver authorization, MCP discovery, group traffic, browser ingress; Docker LLM calls |

Demo results qualify their recorded revision and local environment. They are not
production qualification and do not show that an arbitrary MAS works without changes.
The full guides are the
[Docker NOA guide](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/docker-compose/noa/README.md),
the [OpenShell profile](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/docker-compose/noa/openshell/README.md)
and the [Minikube NOA guide](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/mini-kube/noa/README.md).
