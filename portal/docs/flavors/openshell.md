<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# OpenShell — sandbox supervisor middleware

[Onboard with one YAML](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#openshell-with-one-yaml)
on Docker Compose or Kubernetes. The experimental native adapter requires
a distinct service or Deployment for each agent or MCP identity.

The [NVIDIA OpenShell](https://docs.nvidia.com/openshell/v0.1.6/extensibility/overview)
supervisor routes outbound traffic from sandboxed applications through its proxy.
For selected HTTP/1.x requests, it calls the OpenShell adapter and waits for
authorization before forwarding the request.

The adapter is a Go service that implements `openshell.middleware.v1` (`Describe`,
`ValidateConfig`, `EvaluateHttpRequest`). It uses the shared mediation core to
request a decision from Cognition Fabric.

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
- configured model requests in local experiments only.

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

Start with [Onboard your MAS](../quickstart/agent.md#other-deployments) for
the native `ioc.yaml` profiles. The Kubernetes excerpt below shows Helm
settings, not fields to paste into `ioc.yaml`.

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

    Set `proxy.adapter: openshell` in [ioc.yaml](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/openshell-compose.yaml).
    Supply an existing authenticated gateway, TLS/JWT trust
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

## Technical reference

[OpenShell middleware integration](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/openshell-middleware.md).
