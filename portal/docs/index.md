<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

<a id="cognition-fabric-decisionsapplied-in-path"></a>

# IoC Enforcement Proxy

IoC Enforcement Proxy holds an agent interaction before it takes effect, asks the
Cognition Fabric (CF) for a disposition, applies **allow** or **block**, and sends the
audit evidence to CFN. CF owns policy, context and Cognition Engine orchestration; the
proxy only applies what CF decides.

<div class="button-row" markdown>

[Run the NOA demo →](quickstart/noa.md){ .md-button .md-button--primary }
[See how it plugs into IoC](integration.md){ .md-button }

</div>

## Where it sits in IoC

```mermaid
flowchart LR
    subgraph Proxy[IoC Enforcement Proxy]
        T[Mediation adapter<br/>Envoy, OpenShell or SHADi sender verifier]
        M[Shared Go mediation core]
        T --> M
        M -->|apply| T
    end
    A[Agent] --> T
    M -->|GetDisposition, references only| C[CFN]
    C --> E[Cognition Engines]
    E --> C
    C -->|allow / block| M
    T -->|only if allowed| U[Intended peer, tool or model]
    M -.->|AppendAuditRecord, best effort| C
    style Proxy fill:transparent,stroke:#40d0f4,stroke-width:2px
```

The proxy is the in-path component that the Enforcing tier of the Cognition Fabric
requires: Analytics engines read, Active engines interact, and only an in-path component
can stop a live message or tool call. One Go mediation core is shared by every flavor;
only the adapter that puts it in the traffic path changes.

<a id="two-flavors-for-the-december-release"></a>

## Enforcement flavors

Sidecar and OpenShell are the December release scope. SHADi / AgentBridge is implemented
on `main` and available for experimentation, but remains outside that release.

<div class="grid cards ioc-flavors" markdown>

- **Sidecar** <span class="ioc-status ioc-status--release">release scope</span>

    <span class="ioc-flavor-subtitle">Envoy on Kubernetes</span>

    A Go HTTP filter inside Envoy, generated per workload by the installation controller
    from canonical identities. Covers configured, visible HTTP: A2A, MCP and model calls.

    [Sidecar technical spec →](flavors/sidecar.md)

- **OpenShell** <span class="ioc-status ioc-status--experimental">experimental</span>

    <span class="ioc-flavor-subtitle">Sandbox supervisor middleware</span>

    A Go `openshell.middleware.v1` service that NVIDIA OpenShell calls before forwarding
    selected HTTP/1.x egress from a sandbox. Also hosts AgentBridge A2A/MCP agents.

    [OpenShell technical spec →](flavors/openshell.md)

- **SHADi / AgentBridge** <span class="ioc-status ioc-status--experimental">experimental</span>

    <span class="ioc-flavor-subtitle">Sender authorization over SLIM</span>

    A trusted host uses upstream SHADi's `AgentVerifier` before A2A sends. Native MCP
    uses a separate pinned fork. No external receiver authorization gate.

    [SHADi technical spec →](flavors/shadi.md)

</div>

All three flavors use the same CF client, decision logic, capture policy and direct CFN audit
delivery. All default to fail-closed; only Envoy supports an explicit fail-open
availability posture. [Compare them side by side](flavors/index.md).

## What the proxy guarantees, and what it does not

<div class="ioc-guarantees" markdown>

| It does | It does not |
|---|---|
| Hold a configured item and call CF before upstream execution | Decide locally, select a CE or read SCOPE, trajectories or the Cognition Store |
| Forward only on explicit CF `allow` in the default fail-closed configuration; Envoy can explicitly opt into degraded fail-open forwarding | Modify or inject content (deferred) |
| Deny on CF block, timeout, error or an unsupported action (fail-closed default) | Transparently intercept opaque TLS, HTTP/2, arbitrary gRPC/SLIM or unmatched traffic; SHADi authorizes configured sends at the endpoint |
| Bind MAS, source and destination from deployment identities, not caller headers | Resolve identities from the CFN registry at runtime |
| Deliver audit records directly to CFN through a bounded queue | Keep a database, UI or local audit history; evidence can be lost on overflow or restart |

</div>

## Project status

!!! info "December 15, 2026 delivery"
    [ADR 0045](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md)
    sets the release scope to the Sidecar (Envoy/Kubernetes) and OpenShell flavors,
    including AgentBridge A2A/MCP over HTTP/1.x on OpenShell. The SHADi sender
    authorization adapter is implemented on `main` and follows in a later release;
    its [experimental flavor page](flavors/shadi.md) distinguishes upstream A2A from
    the native MCP fork dependency.
    Dated demo campaigns record scoped local evidence against real CF/SCOPE services;
    they are not production qualification or proof of arbitrary-MAS compatibility.

## Next steps

<div class="grid cards" markdown>

- **Understand the contract**

    Request fields, registered metadata, deadlines, failure posture and audit semantics.

    [IoC integration →](integration.md)

- **Try it end to end**

    Bring up NOA, a published A2A trip-planner MAS, with real CF decisions and a demo CE.

    [NOA quick start →](quickstart/noa.md)

- **Enroll your own MAS**

    The `ioc-scaling` CLI configures owner-supplied Compose or Kubernetes workloads.

    [Setup CLI guide →](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md)

</div>
