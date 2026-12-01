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
is blocked by a CF decision before it reaches the specialist, tool or model; and with CF
stopped, governed calls fail closed.

## 1. Prerequisites

=== "Docker Compose"

    - Docker with Compose v2, GNU Make, Git and Python 3.
    - A [`cognition-fabric`](https://github.com/ioc-project/cognition-fabric) checkout **next
      to** this repository, at a revision that includes CF #139 (merged 2026-11-26).
      `DEMO_CFN_DEPLOYMENT_ROOT` overrides its location.
    - An OpenAI-compatible model gateway: `AI_GATEWAY_BASE_URL` and `AI_GATEWAY_API_KEY`.
    - Pull access to the NOA application image named by `DEMO_MAS_IMAGE` in the demo `.env`.
    - Free local ports `18090` (NOA UI), `18095` (NOA API), `9000` and `9001` (CF management and UI).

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
```

## 3. Configure

=== "Docker Compose"

    ```sh
    cp ../cognition-fabric/.env.example ../cognition-fabric/.env
    # In ../cognition-fabric/.env: set AI_GATEWAY_BASE_URL and AI_GATEWAY_API_KEY,
    # and add CACHE_ENABLED=false so repeated requests receive fresh evidence.

    python3 -m pip install -r demos/docker-compose/noa/requirements.txt
    cp demos/docker-compose/noa/.env.example demos/docker-compose/noa/.env
    chmod 600 demos/docker-compose/noa/.env
    ```

    The demo `.env` holds the installation policy: `CF_ENFORCEMENT_ADDRESS`,
    `CF_ENFORCEMENT_TIMEOUT=2s`, `ENFORCEMENT_FAILURE_POSTURE=fail_closed`, capture and
    queue limits. The launcher validates `cf-contract.json` against the rendered CF
    services before it starts anything.

=== "Minikube"

    ```sh
    python3 -m pip install -r demos/mini-kube/noa/requirements.txt
    cp demos/mini-kube/noa/config/.env.sample demos/mini-kube/noa/config/.env
    # Set AI_GATEWAY_BASE_URL, AI_GATEWAY_API_KEY and NOA_LLM_MODEL in that file.
    ```

    Use an isolated profile with `NOA_K8S_PROFILE=ioc-noa-<name>` and its own `KUBECONFIG`
    if you already run Minikube; startup preserves your active kubectl context.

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

    For Kubernetes, use `infra=mini-kube` with `up`, `attach`, `verify`, `mcp-verify` or
    `down`. Full OpenShell verification there also needs an independent model receiver
    (`NOA_OPENSHELL_LLM_RECEIPT_URL`) and explicit `NOA_OPENSHELL_ALLOW_OUTAGE_TESTS=true`;
    `mcp-verify` needs neither.

Useful options: `images=pull` uses published enforcement images instead of building them,
`build=false` reuses images you already built, and `make demo-help` lists every action.

## 5. Try it

| Open | URL |
|---|---|
| NOA trip planner UI | <http://localhost:18090> |
| CFN management UI (Docker) | <http://localhost:9001> |

1. Ask NOA to plan a trip. The moderator delegates to the specialists, calls the MCP tool
   and the model; each governed call is allowed by CF.
2. Ask again with a card or passport number in the request. When that content is
   delegated, sent to the tool or sent to the model, the demo CE's content rule returns
   **block** and the call never reaches its destination.
3. Inspect the decisions in CFN: every record carries the canonical MAS, source and
   destination IDs, the disposition and the applied outcome.

`verify` automates this. For Envoy it checks the UI-to-moderator flow, delegation to all
three specialists, real MCP and model execution and native telemetry; a sensitive
delegation blocked with no specialist execution; a neutral allowed control; specialist
non-execution during CFN/SCOPE outages; and five MCP and model allow/block cases.
Evidence is written to `integration-results/noa/<run>/evidence.json`.

## 6. Switch flavors or bring your own MAS

```sh
# Same MAS, same IDs, different enforcement point
make demo name=noa adapter=openshell build=false
make demo name=noa adapter=envoy build=false
```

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

Demo results qualify their recorded revision and local environment. They are not
production qualification and do not show that an arbitrary MAS works without changes.
The full guides are the
[Docker NOA guide](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/docker-compose/noa/README.md),
the [OpenShell profile](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/docker-compose/noa/openshell/README.md)
and the [Minikube NOA guide](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/mini-kube/noa/README.md).
