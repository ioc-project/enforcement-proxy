<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# SHADi / AgentBridge

<span class="ioc-status ioc-status--experimental">experimental</span>

The SHADi flavor authorizes **outgoing A2A messages before transport**. A trusted Rust
host installs our verifier through SHADi's public `AgentVerifier` extension point and
calls the shared Go enforcement backend over mTLS. After explicit CF allow, the host
sends directly to its peer over SLIM. There is no central enforcement relay.

!!! warning "Implemented does not mean released"
    A2A sender authorization is implemented on this repository's `main` using unmodified
    upstream SHADi. Native MCP has a separate experimental fork dependency. SHADi remains
    outside the December release scope under
    [ADR 0045](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md).
    This page documents existing functionality, not a new release or security qualification.

## What is available today?

| Path | Implementation | Dependency and scope |
|---|---|---|
| **A2A over SLIM** | `ioc-shadi-host` + `ioc-shadi-verifier` on our `main` | Public upstream `AgentVerifier`; point-to-point sender authorization |
| **MCP over SLIM** | `ioc-slim-mcp-host` on our `main`, reusing the same Go endpoints | Pinned `slim-mcp-rust` fork with `McpVerifier`; `tools/call` only |
| **LLM HTTP(S)** | Not intercepted by either verifier | Docker NOA calls remain unmediated; native Kubernetes NOA uses a separate trusted provider mediator |

A2A pins unmodified [SHADi `9d7d3b1`](https://github.com/agntcy/shadi/tree/9d7d3b166d5c88f033951ba0dca913c49422b75f),
not a private hook fork or a moving upstream `main`. The public channel builder installs
the verifier; no SHADi source patch is needed.

MCP pins [fork revision `39f0b84`](https://github.com/copasseron/slim-mcp-rust/tree/39f0b849fa71b7beb124f762a75414010f180087).
As checked on December 3, 2026, [upstream PR #48](https://github.com/agntcy/slim-mcp-rust/pull/48)
is closed without merge. **Our host is on `main`; its verifier extension is not released
upstream.** Cargo fetches the immutable revision, so no sibling checkout or manual patch
is required. The [native MCP host contract](https://github.com/ioc-project/enforcement-proxy/blob/main/crates/ioc-slim-mcp-host/README.md)
owns migration and requalification requirements.

## A2A message path

```mermaid
sequenceDiagram
    autonumber
    participant A as Sending application
    participant H as Trusted sender host
    participant V as Go verifier / shared core
    participant C as CFN
    participant P as Destination host
    participant B as Receiving application
    A->>H: Request + activity reference (private IPC)
    H->>H: DID proof + AgentVerifier.verify_request()
    H->>V: POST /evaluate (mTLS, metadata only)
    V->>C: GetDisposition(activity trace/span, identities)
    C-->>V: Disposition
    V-->>H: Correlated verdict + authorization record ID
    V--)C: Authorization audit (best effort)
    alt Explicit allow and current activation grant
        H->>P: A2A over SLIM
        P->>P: Destination DID, signature and membership checks
        P->>B: Execute request
        B-->>P: Result
        P-->>H: A2A reply over SLIM
        H-->>A: Result
        H--)V: Linked sender observation (mTLS)
        V--)C: Reply audit (best effort)
    else Block or authorization failure
        H-->>A: Error (transport not invoked)
    end
```

The Go service authenticates the host certificate and binds it to configured MAS/source
IDs and permitted destinations. Agent-supplied identity claims cannot override that
registry. It reuses the existing CF client, decision logic and audit delivery; there is
no separate policy engine or aggregator.

Only an explicit, correlated allow permits sending. CF block, unsupported actions,
invalid references, queue saturation, TLS/HTTP failures and timeouts fail closed.
The bounded worker reuses its HTTPS client, includes queue wait in the deadline and
does not release a late approval. Both the verifier and sender check the generated
activation grant; revocation or expiry can invalidate an allow before transport.

## Decisions, responses and trace identity

- CF receives the protected activity's `trace_id` / `span_id`, not the message body.
  The active send span is retained separately, as are evaluation and message IDs.
- The host expects an existing activity reference. Evidence publication belongs to the
  application integration; a reference alone does not prove that the CE can read its content.
- Authorization records describe the decision, not completed agent execution. The trusted
  sender reports replies/errors through private mTLS `POST /observations`, linked by the
  authorization record ID.
- A received reply is **not a receiver authorization gate**. The destination's identity
  checks do not consult the external CF policy service a second time.
- Audit uses the same bounded, volatile CFN delivery path as other flavors. Records can
  be lost; observation delivery never retroactively authorizes or cancels a send.

See the [shared integration contract](../integration.md) and the
[SHADi sender specification](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/shadi-verifier.md)
for wire fields, capture limits and runtime configuration.

## MCP and sandbox boundaries

The native MCP sender uses a separate `McpVerifier`, not A2A's `AgentVerifier`.
It holds `tools/call` before SLIM publication, authorizes the configured source,
destination and tool, then reports the linked response. Initialization and discovery
are not authorization decisions. Tool arguments are not sent in CF metadata, and
there is no external receiver gate or MCP MLS enforcement claim.

The host/verifier and their credentials are trusted. Legacy Docker SHADi is a cooperative
integration, **not a non-bypassable sandbox guarantee**. The generated native Kubernetes
profile adds private IPC, separate application/host UIDs, host-only credentials and the
[node guard](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/node-guard/README.md).
That boundary must be qualified on the actual cluster; sender authorization alone cannot
protect an alternate application network path or a compromised host.

Native NOA model requests use a
[separate provider mediator](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/shadi-verifier.md#native-provider-mediator-implementation-2026-11-18-draft).
This is not automatic HTTPS interception or an LLM capability of `AgentVerifier`.
Neither A2A nor native MCP sender authorization covers group traffic.

## Try the existing NOA demo

Complete the [NOA prerequisites and configuration](../quickstart/noa.md), then select
the **SHADi / AgentBridge** run tab (`adapter=shadi`). It uses the same NOA UI, canonical
identities, CF services and demo CE as the other flavors. The page separates Docker
coverage from native Kubernetes requirements and links the existing verification drivers.

For another MAS, the [setup CLI](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md)
and controller require canonical IDs, exact workload references and a supported host
integration. No policy SDK is added to the agent's business logic, but that is **not** a
promise of zero changes for arbitrary agents: transport/IPC adaptation and activity
instrumentation remain integration prerequisites.

## Sources and evidence

- [Sender authorization contract](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/shadi-verifier.md)
- [Native MCP implementation and dependency](https://github.com/ioc-project/enforcement-proxy/blob/main/crates/ioc-slim-mcp-host/README.md)
- [ADR 0041: sender verifier replaces the relay](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0041-shadi-sender-verifier-replaces-slim-relay.md)
- [Docker NOA verification and dated runs](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/docker-compose/noa/README.md#what-verify-proves)
- [Native NOA validation](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/mini-kube/noa/docs/validation.md)

Those runs qualify their recorded versions and environments, not every deployment of
upstream SHADi or a production release. A documentation build is not a live runtime test.
