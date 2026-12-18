<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Sidecar — Envoy on Kubernetes

The Sidecar flavor runs the shared Go mediation core as an Envoy HTTP filter next to each
governed workload. The installation controller generates the Envoy configuration, routes,
clusters and per-Pod bindings from canonical identities and the application's own
connection settings; there are no handwritten route lists.

## Request path

```mermaid
flowchart LR
    subgraph Pod[Governed Pod]
      APP[Agent container] --> ENV
      subgraph ENV[Envoy sidecar]
        W[Wasm traceparent<br/>preserve mode] --> HM[Header-mutation<br/>trace bridge] --> GO[Go filter<br/>mediation core] --> R[Router]
      end
    end
    GO -->|GetDisposition| CFN[CFN]
    CFN -->|allow / block| GO
    R -->|allow only| UP[Peer agent, MCP server<br/>or model gateway]
    GO -.->|AppendAuditRecord| CFN
```

1. Istio CNI redirects the workload's traffic to the sidecar; the controller configures a
   default-deny HTTP policy with one route per declared connection.
2. The Go shared library loads through `envoy.filters.http.golang` before the router.
3. For each matched route the filter resolves the configured MAS, source and destination,
   classifies the item (`l9_message` or `tool_call`) and calls CF.
4. On `allow` the router forwards the original request; on `block` or a fail-closed CF
   failure Envoy returns a local `403`. The audit record distinguishes the two.
5. Envoy records transport completion (`completed` or `attempted`) from router
   end-of-stream provenance, then queues the final record for CFN.

## Identity binding

- **Source:** the downstream certificate must be presented, validated by Envoy and carry the
  route's exact `source_uri_san`. Operator-managed outbound traffic may instead use the
  protected local Pod/ServiceAccount binding with individual Pod approval.
- **Destination:** Envoy's resolved upstream cluster must equal the route's
  `upstream_cluster`.
- Both checks run before the CF call and again before forwarding an `allow`. Caller headers
  cannot replace configured IDs.

## Trace propagation

Operator-managed Istio chains run preserve-mode Wasm, a native header-mutation bridge, the
Go filter and the router. The bridge hands the active trace/span IDs to Go when the
request has no original carrier; the router later injects the tracer's complete carrier
with its real sampling flags. The original carrier is never rewritten.

## What is mediated

| Traffic | Covered when |
|---|---|
| Agent-to-agent (A2A over HTTP) | An explicit configured route matches visible HTTP |
| MCP tool calls | A configured route matches; no general MCP message classification is claimed |
| Agent-to-model | Configured visible HTTP to the model gateway; opaque TLS is excluded |
| Callbacks and replies | Only the configured direction and route |

Not covered: opaque application TLS (the proxy does not implement TLS/CONNECT
interception), unmatched routes, and ingress the profile leaves unmediated (in NOA, the
caller's HTTP ingress). Untrusted agents also need physical containment:
enforced NetworkPolicy and the Istio CNI profile, not only URL rewriting.

## Install on Kubernetes

Start with [Onboard your agent](../quickstart/agent.md) for prerequisites and variables.

The [Helm chart](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/README.md)
installs the installation controller; it deploys no database, audit service or UI. CFN,
SCOPE and Istio are external.

**Prepare the node guard first.** The
[native containment guide](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/node-guard/README.md#installation-inputs)
defines the administrator-owned signing Secret, public key, immutable guard and
derivative proxy artifacts, exact CNI conflist and approved DNS Service/endpoint IPs.
Enable and configure the chart's `nodeGuard` values and qualify that platform before
enrolling protected workloads. Istio and NetworkPolicy alone do not satisfy this
profile's startup fencing contract. The following is the **operator/identity portion**
of the values, not a complete installation file:

```yaml
operator:
  enabled: true
  installationID: production-agents
  workloadNamespaces: [agents]
  runtime:
    CF_ENFORCEMENT_ADDRESS: cfn.example.internal:9003
    CF_ENFORCEMENT_TIMEOUT: 2s
  release:
    bundleConfigMap: <qualified Envoy bundle ConfigMap>
  istio:
    telemetryProvider: <existing Istio telemetry provider>
  identities:
    travel-prod-identity:
      namespace: agents
      adapter: envoy
      identity: |
        workspace: default
        mas_id: "<MAS ID>"
        workloads:
          - workload_ref: kubernetes:agents/Deployment:planner-api
            kind: agent
            agent_id: "<agent ID>"
          - workload_ref: kubernetes:agents/Deployment:tools-api
            kind: mcp_server
            mcp_server_id: "<MCP server ID>"
        external_destinations:
          - setting: AI_GATEWAY_BASE_URL
            agent_id: "<provider ID>"
```

Each identity entry becomes a protected, labelled ConfigMap. The controller stages a
generation, revokes stale admissions, qualifies each physical binding and only then grants
a bounded activation lease. Platform requirements: Istio with the pinned CNI profile,
enforced NetworkPolicy (Calico in the demos) and dedicated per-workload ServiceAccounts.

The [`ioc-proxy-cli` CLI](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md)
bundles the same chart. For [single-file onboarding](../quickstart/agent.md),
supply the Kubernetes workload names in `ioc.yaml` and use `ioc-proxy-cli up -f ioc.yaml`
after checking the plan. To generate separate v1 inputs instead, run
`ioc-proxy-cli init --adapter envoy --infra kubernetes ...`, then `doctor`,
`compatibility --input-file rendered-workloads.yaml`, `plan` and `up`.
Store the rendered inputs in `proxy.application_files` to repeat their checks at enrollment.

## Develop on Docker Compose

The [Compose runtime](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/compose/enforcement-proxy-runtime/README.md)
uses the same controller model. Set `RUNTIME_ADAPTER=envoy` in the installation
environment, supply the canonical identity file, and run:

```sh
cd /absolute/path/to/application
RUNTIME_ENV="$PWD/integration.env" \
  /absolute/path/to/enforcement-proxy/scripts/runtime/run-enforcement-proxy-runtime.sh up
```

The controller derives an internal outbound gateway, routes, clusters and the
`mediation.outbound` specification from native A2A/MCP/LLM connections.

## Evidence and limits

Controlled integration gates (`make integration-test`) exercise real Envoy TLS/route
binding, Go and Wasm filters and CFN append. Dated native campaigns record actual Istio/CNI
redirect, allow/block/CF outage, replica qualification and lease recovery on Minikube.
These establish scoped local evidence, not production CF/CE or release qualification.

## Technical reference

[Traffic paths](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/traffic-paths.md),
[enforcement rules](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/enforcement-rules.md),
[automatic adapter setup](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/adapter-setup.md),
[Helm adapter selection](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/helm-adapter-selection.md).
