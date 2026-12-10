<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# OpenShell — sandbox supervisor middleware

<span class="ioc-status ioc-status--release">December release scope</span>
<span class="ioc-status ioc-status--experimental">experimental adapter</span>

[NVIDIA OpenShell](https://docs.nvidia.com/openshell/v0.1.6/extensibility/overview) is a
sandboxed runtime for autonomous agents. Its supervisor owns each sandbox's network
namespace and forces egress through its proxy. Before forwarding an admitted HTTP/1.x
request, the supervisor calls registered **middleware**. The proxy's OpenShell adapter is
that middleware: a Go service implementing `openshell.middleware.v1` (`Describe`,
`ValidateConfig`, `EvaluateHttpRequest`) on top of the shared mediation core.

This flavor replaces the proxy-owned container supervisor that will not be built, and it
is the December enforcement point for **AgentBridge agents running in OpenShell sandboxes**.

## Pinned upstream

| Item | Pin |
|---|---|
| OpenShell | Official v0.1.6, revision `ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47`, no upstream patches |
| Contract | [`supervisor_middleware.proto`](https://github.com/NVIDIA/OpenShell/blob/ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47/proto/supervisor_middleware.proto) at that revision |
| Images | Official gateway, supervisor and sandbox images pinned by digest |

The v0.1.6 contract is a research preview; record its compatibility risk when upgrading.

## Request path

```mermaid
sequenceDiagram
    autonumber
    participant AG as Agent in sandbox
    participant SV as OpenShell supervisor proxy
    participant MW as IoC middleware (Go)
    participant C as CFN
    participant UP as Peer / MCP server / model
    AG->>SV: HTTP/1.x egress (A2A, MCP tools/call, model)
    SV->>SV: Network + L7 admission, selector match
    SV->>MW: EvaluateHttpRequest (TLS + extension JWT)
    MW->>MW: Verify JWT, bind sandbox ID to canonical MAS/member
    MW->>C: GetDisposition (ioc.adapter=openshell_middleware)
    C-->>MW: allow | block
    MW-->>SV: allow | deny
    alt allow
        SV->>UP: Forward original request
    else deny
        SV-->>AG: Platform-owned denial
    end
    SV--)MW: PRE_RETURN response observation (best effort)
    MW--)C: AppendAuditRecord (async)
```

The hook runs at `HTTP_REQUEST/PRE_CREDENTIALS`: after OpenShell's network and L7
admission, before credentials are attached or anything is sent upstream.

## Decision rules

- Only an explicit CF **allow** forwards. Block, timeout, error, invalid references or an
  unsupported action return **deny**.
- Generated registrations pin `on_error: fail_closed`, so a middleware outage also denies.
- The middleware never returns replacement content or header mutations, and never
  forwards requests itself.
- After authentication binds a known workload, local admission failures (body limit,
  saturation, inactive binding, invalid deadline) are denied and recorded without a CF call.

## Authentication and identity

| Layer | Mechanism |
|---|---|
| Middleware server | TLS with normal hostname verification; `tls_ca_cert_path` supports a private CA bundle |
| Gateway and supervisor calls | Gateway-signed EdDSA extension JWT: `typ=openshell-ext+jwt`, issuer `openshell-gateway:<gateway_id>`, exact audience, `exp`/`nbf` and caller kind |
| Signing trust | One operator-provided Ed25519 public key; `kid` is not a trust selector, no JWKS lookup |
| Workload | Sandbox ID bound to the controller's canonical MAS/member mapping; application headers cannot select a caller |

OpenShell v0.1.6 has no middleware mTLS client authentication and no overlapping signing-key
rotation. Plaintext `allow_insecure_transport` sends no credentials and is excluded from
packaged setup.

## What is selected

The NOA profile selects exact method, scheme, host, port and path targets with no query:

- configured A2A sends;
- MCP `tools/call`;
- configured model requests (local experiments; the LLM release scope is a
  [proposed amendment](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0046-proposed-december-llm-http-coverage.md)).

MCP discovery, bodyless GET event streams and DELETE session termination are explicit
protocol-only routes that cannot carry a message past CF. Telemetry has its own endpoint
and is not governed business traffic. Browser ingress reaches the moderator through
OpenShell forwards and is not gated.

**Excluded:** HTTP/2 and HTTP/3, gRPC and SLIM, post-upgrade WebSocket frames, `tls: skip`
endpoints and opaque TLS. Ungranted hosts and ports are denied by OpenShell policy.

## Response observations

`HTTP_RESPONSE/PRE_RETURN` is a separate stream correlated by gateway, sandbox and request
IDs. Its bounded, expiring observations enrich the audit record; they are not a receiver
execution receipt, a second authorization or a client-delivery guarantee.

## Install

Start with [Onboard your agent](../quickstart/agent.md) for prerequisites and variables.

=== "Kubernetes"

    The [Helm chart](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/operator.md#experimental-native-openshell)
    runs the native OpenShell backend through the official Agent Sandbox controller.

    ```yaml
    openshell:
      enabled: true
      agentSandboxInstalled: true   # Agent Sandbox controller and CRDs are installed
      cniQualified: true            # generated NetworkPolicies are enforced by your CNI
    operator:
      runtime:
        CF_ENFORCEMENT_ADDRESS: cfn.example.internal:9003
        OPENSHELL_CLIENT_IMAGE: <digest-pinned client image>
        OPENSHELL_MIDDLEWARE_IMAGE: <digest-pinned middleware image>
    ```

    Gateway, sandbox and supervisor images default to official v0.1.6 digests. The public
    demo profile also needs a compatible containerd runtime with Strict supplementary-group
    support and enforced Calico policies.

=== "Docker"

    Set `RUNTIME_ADAPTER=openshell` in the [Compose runtime](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/compose/enforcement-proxy-runtime/README.md)
    installation environment. Supply an existing authenticated gateway, TLS/JWT trust
    and middleware registration; the generic installer does not bootstrap gateway trust.
    The controller provisions sandboxes and binds discovered UUIDs to canonical IDs.
    The gateway needs trusted Docker access; workloads never receive the Docker socket,
    signer, middleware keys or installation state.

Workload rules: MCP services run exactly one replica (the ingress tunnel balances per TCP
connection, not per MCP session), and each sandbox's policy and readiness are qualified
before application processes are released.

## Evidence and limits

Dated NOA campaigns against real CF/SCOPE services passed allow/deny with independent
destination counts, A2A/MCP/model denial, concurrent A2A, selected bypass probes and
middleware/CF outage and recovery, on Docker and on a compatible containerd Kubernetes
host. They qualify their recorded revisions and environments, not production, release
SLOs or universal non-bypassability. A burst of two full model fan-outs exceeded the CF
deadline and failed closed; that stress profile is not qualified.

Specification: [OpenShell middleware integration](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/openshell-middleware.md).
Decision: [ADR 0045](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md).
