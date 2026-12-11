# Glossary

Project terminology. Current behavior is defined in the [architecture](architecture.md) and
[specifications](specs/README.md); historical ADR wording does not override those descriptions.

## IoC Enforcement Proxy

The public project name. Its adapters apply CF dispositions and send evidence to CFN;
its installation controllers configure supported workloads. The generic setup helper is
packaged as `ioc-proxy-cli` (`ioc_proxy_cli` in Python). Legacy technical identifiers are
explained in the [naming convention](README.md#project-naming).

## A2A

Agent-to-agent protocol. Envoy and OpenShell mediate selected A2A over visible HTTP. This does not establish L9 group support or non-HTTP transport coverage.

## AI Agent Pod

Kubernetes workload placement containing an agent and potentially an injected Envoy proxy. OpenShell uses native sandbox workloads; placement depends on the adapter.

## ADR

Architecture Decision Record. Proposed, Accepted and Superseded describe decision lifecycle, independently of implementation and runtime evidence.

## AgentBridge

AgentBridge applications can run in OpenShell sandboxes, with their A2A/MCP HTTP/1.x calls authorized through OpenShell middleware (ADR 0045). The former proxy SLIM relay and SHADi sender-host flavor are retired by ADR 0051. The name remains valid for AgentBridge on OpenShell and AGNTCY's separately named project; it does not imply a third supported adapter.

## Active Cognition Fabric APIs

The middle tier of the fabric's API ladder. *"Allows CEs to engage directly with the MAS and its
tools"* — wire labels are `Messages to/from MAS` and `(Read-only) Tool Calling`. A CE on this tier
can talk to the MAS but cannot change what it does. Named consumers: the fact-checking CE and the
Interrogation for Detective Agent CE. Does **not** require the proxy in-path. Compare
[Enforcing Cognition Fabric APIs](#enforcing-cognition-fabric-apis) and
[Analytics Cognition Fabric APIs](#analytics-cognition-fabric-apis).

## Actor

A participant in a MAS interaction; not automatically an authenticated transport identity.

## Aggregator

External audit storage and readback belong to CFN; the proxy has no local history API.

## Analytics Cognition Fabric APIs

The read-only tier of the fabric's API ladder. *"These APIs are exposing the observability data but
do not allow to interfere with the MAS. CEs consume them for a pure analytics purpose."* Named
consumers: Security Detections and CASA. Exchanges `Query` / `Notify` with
[CF ingestion](#cf-ingestion), which is where the observability data the tier exposes comes from.

## Audit record

Proxy-produced evidence, delivered asynchronously through a bounded volatile queue directly to CFN. CFN owns persistence and read access; the proxy has no database, local readback API or UI (ADR 0047). Direct delivery is implemented for Envoy and OpenShell; named local OpenShell campaigns establish scoped evidence; release qualification (`hck.2`) and production qualification remain open. Delivery is best effort; both allow and block records can be lost. See the [request-log specification](specs/request-log.md).

## BFF

Former proxy backend-for-frontend and audit/settings APIs, removed under ADR 0047. The OSS
proxy has no BFF or frontend. The separate NOA application UI remains.

## Beads

Durable project work tracking through `bd`. The `.beads/issues.jsonl` snapshot on `main`
is authoritative and is the cross-checkout synchronization channel; local Dolt is a
disposable working copy. Use the guarded [synchronization workflow](README.md#beads-synchronization).

## Black-box

A workload without the project’s application instrumentation. The prototype can test mediation on supported paths, but full black-box tracing and arbitrary-workload compatibility are unproven.

## Blast radius

A charter section: the consequence of success, failure, or being wrong. Current allow/block
enforcement can deny or delay configured interactions. Deferred `modify` and `inject` would
add the ability to alter interaction content.

## Bypass / non-bypassability

Whether a workload can reach a target without the intended mediator. Repointing a caller, owning PID 1 or recording traversing traffic alone does not prove non-bypassability.

## CASA CE

A target governance CE invoked by CF; a CASA-shaped deterministic fixture is not the production CE.

## CE

Cognition Engine: policy/context processing reached and orchestrated by CF. The proxy never owns its registry or direct connection.

## CF

Cognition Fabric: the proxy’s fabric counterparty, owning context and CE orchestration. Its [monorepo](https://github.com/ioc-project/cognition-fabric) contains the APIs, CFN runtime and management plane. Published Enforcement is consumed; full tracing remains deferred.

## CF ingestion

Fabric-side acceptance and indexing of content or events. The proxy appends audit records
directly to CFN. The CF tracing RPC remains deferred.
Pre-decision availability and exact call/session binding were confirmed proven by Rafael
on 2026-10-28 (`2my.4`, `3aam` closed); production release qualification remains separate.

## Cilium

Deferred deployment target. Whether it can mediate the required items or only observe flows remains an open spike; no current enforcement capability is established.

## COGS CE

A Cognition Engine associated with the Cognition Store and the fabric. Like every other
[CE](#ce) it is reached by **CF**, not by the proxy — its placement inside the fabric changes nothing
about the proxy's CF-owned
[Enforcement contract](#enforcement-contract) and audit append API.

## Cognition Store

Where all CE results are stored. Offers APIs for CEs to `Publish` findings and to `Retrieve/Notify`
on other CEs' findings, so insights compound and *prior findings enrich the next submission*.

**The proxy does not read it.** `Publish` / `Retrieve-Notify` is a CE-side exchange inside
[CF](#cf); the proxy has no fabric read path. Enforcement is published; tracing is deferred,
and CFN audit delivery uses its published ingestion API, including the adopted OpenShell middleware variants. The former
question of which CF surface exposes the Store (`ioc-scaling-enforcement-proxy-ezb`) is therefore
not this project's to answer — retired 2026-07-30.

## Cognitive Governance

The IoC capability concerned with guardrails: *"cognition engines act as either accelerators that speed
up collective problem-solving, or guardrails that enforce compliance, safety, and constraints."*
Known internally as [GATS](#gats).

## Cognitive observability

Observing agent interactions and their context. Current proxy evidence is its best-effort audit
record and trace identity; full event/trajectory export to CF remains deferred.

## Container supervisor

Historical target for a proxy-owned Go PID-1 process using transparent netns redirection (ADR 0017). ADR 0045 replaces it with OpenShell's supervisor and its egress middleware hook; no proxy-owned supervisor will be built.

## Containment layer

Restricting where a workload can send traffic, distinct from CF mediation. Envoy node protection and OpenShell sandbox policy require platform qualification; containment adds no semantic mediation coverage. The former SHADI worker integration is retired under ADR 0051.

## Delegation vs transparent interception

Delegation changes client routing/configuration; transparent interception changes deployment
routing. Current paths differ: Compose Envoy rewrites configured destinations, Istio redirects
selected workload traffic, and OpenShell owns sandbox egress. See [traffic paths](specs/traffic-paths.md) for each boundary.

## Detective Agent

The use case the architecture diagram is worked through. Its **Detective Investigations enforcement
layer** is a named consumer of the Enforcing tier, and an **Interrogation for Detective Agent CE**
consumes the Active tier.

## Disposition

CF-returned action. Initial implementation applies allow/block and explicitly rejects modify/inject/unknown actions. CF failure is a separate degraded outcome.

## Dolt

Disposable local database backing Beads. The `.beads/issues.jsonl` snapshot on `main` is authoritative;
synchronize through `scripts/beads/main_sync.py` in the primary checkout. The `refs/dolt/data`
workflow is retired. See [Beads synchronization](README.md#beads-synchronization).

## Deployment flavor

Historical target catalog in ADR 0007. ADR 0051 narrows current implemented adapters to Envoy and OpenShell; infrastructure and supporting signals are not additional adapters.

## eBPF

The NOA demos use a scoped namespace MCP ingress guard with a one-shot privileged loader.
It provides packet isolation, not CF decisions. Host tracing loaders/propagators remain retired;
passive consumption of externally produced signals is separately deferred.

## eBPF propagator

Retired proxy component under ADR 0018. Not a current command, DaemonSet or implementation task.

## Enforcement contract

CF-owned ioc.cf.enforcement.v1 GetDisposition, currently reference-only. Pre-decision evidence and exact call/session binding are confirmed complete. Workspace is no longer a pending agreement; configurable timeout and NOA measurements were accepted by Rafael on 2026-10-28 (`2my.6` closed). Proposed response enrichment and production release qualification remain open. Direct CFN audit delivery, including OpenShell middleware variants, is implemented for Envoy and OpenShell.

## Enforcement Proxy

In-path mechanism applying CF decisions on configured, supported traffic. Does not evaluate policy locally or claim coverage of bypassed/opaque traffic.

## Enforcing Cognition Fabric APIs

The top tier of the fabric's API ladder, and the reason this project exists. They *"allow to block
or modify tool calls, L9 messages or inject more messages in an L9 interaction. **They need the
enforcement proxy to be in-the-middle** of the agent interaction and have the ability to determine
what to do (block/modify)."* The only tier that can change what a MAS does, and the only one that
cannot exist without an in-path component. Named consumers: the Detective Investigations
enforcement layer and CASA. The current [reference-only enforcement request](specs/enforcement-contract.md) is published and consumed.
Pre-decision evidence qualification was confirmed by Rafael on 2026-10-28 (`2my.4`, `3aam` closed). Proposed response extensions and remaining CF agreements stay under `ioc-scaling-enforcement-proxy-2my`.

## Envoy

Host for the Go HTTP mediation shared library and Rust traceparent Wasm extension. Current Compose pins the contrib build; scoped Istio adoption is implemented with bounded Minikube qualification.

## Explorer UI

Historical proxy debugging UI, removed from the OSS distribution on 2026-11-09.
The mediation-core HTTP/gRPC query and settings APIs were also removed under ADR 0047.
Audit read access belongs to CFN. The separate NOA application UI remains in the demo.

## GATS

IoC governance capability relying on CF/CE decisions and an in-path enforcement mechanism.

## Gray-box

Mixed-control deployment where only some agents or paths can be configured/instrumented. Coverage and trust boundaries must be stated per path.

## Hierarchical name

SLIM address rendered as an org/namespace/app triple. A free-text demo label does not establish a valid name or authenticated peer identity.

## Hosted AgentBridge

Historical cooperative integration target inside AGNTCY agentbridge, retired with the SLIM/SHADi flavor under ADR 0051. Distinct from AgentBridge applications running on OpenShell.

## Inject

Deferred disposition adding explicitly attributed fabric-origin messages. No current adapter implements it.

## Interceptor SDK

Unscheduled cooperative in-process mediation target, distinct from an OpenTelemetry SDK. No implementation or quickstart exists in sdk/.

## IoC

Internet of Cognition. The initiative this project belongs to. Its core is the [L9](#l9) protocol working
with [SCOPE](#scope).

## L7

Application-layer transport visibility; it does not imply L9 semantic interpretation.

## L9

IoC message/interaction semantics owned by the L9 project. Generic HTTP route selection is not proof of L9 parsing or whole-episode enforcement.

## Local 403

HTTP denial generated by Envoy for a CF block or fail-closed CF failure; audit distinguishes the two. Unsupported dispositions use explicit failure instead.

## MLS

Message Layer Security used by external SLIM sessions. ADR 0039 records the historical relay termination trade. That proxy transport is retired under ADR 0051; no current MLS mediation guarantee is claimed.

## MAS

Multi-Agent System. The system the proxy protects. Used both for the whole system and for the agent
cluster inside it. IoC targets *"both personal and enterprise MAS applications, distributed and
gray-box scenarios."*

## MAS-Lab

An IoC environment for exercising multi-agent systems; the venue where this proxy's charter
KPIs are measured (ADR 0040).

## MCP

Model Context Protocol. Envoy and OpenShell mediate configured visible HTTP tool calls, including selected `tools/call` requests. The native MCP/SLIM sender is removed under ADR 0051; HTTP support does not imply support for every MCP transport or control method.

## Mediation

Holding a supported interaction, requesting CF disposition, applying it before upstream execution and producing final evidence.

## Mediation adapter

Transport-specific arrival, identity resolution, forwarding/denial and lifecycle around the shared Go core. Current implementations: Envoy and OpenShell middleware. AgentBridge on OpenShell uses that middleware, not another adapter.

## Moderator

SLIM group participant involved in admission. Historical source inspection found it participates and has group keys; no non-participating plaintext-blind moderation claim is valid here.

## Modify

Deferred disposition changing an item. Replacement/patch semantics and content are not implemented.

## Mycelium

The IoC reference implementation and playground. Considered as a venue; it has no December role
under ADR 0040.

## OpenShell

NVIDIA's sandboxed agent runtime. Its supervisor owns the sandbox network namespace and routes egress through a proxy that can call supervisor middleware. Under ADR 0045 it supplies the December supervisor runtime and hosts AgentBridge agents. The research-preview v0.1.6 middleware contract is pinned; main implements the Go adapter, Docker planner and Kubernetes operator/Agent Sandbox integration with scoped local real CF/OXP evidence. Production and release/SLO acceptance remain separate.

## OpenTelemetry-based SDK

Instrumentation producing application traces; separate from the interceptor SDK. Full tracing is deferred.

## Operator

Shared automatic setup controller for Docker/Compose and Kubernetes. It reconciles supplied
canonical identities, profiles, physical bindings and activation leases. Docker supports Envoy
and OpenShell; Kubernetes supports Istio Envoy and native OpenShell through Agent Sandbox. Scoped local qualification is
documented; production and release qualification remain separate. Adapters share the Go mediation
core in process and deliver audit records directly to CFN; there is no separate audit service. See [automatic setup](specs/adapter-setup.md).

## Optionality

A charter section: the plausible graduation paths that may emerge from the work.

## SCOPE

[Observability project](https://github.com/ioc-project/scope), formerly OXP.
The managed CF integration deploys `ioc-analytics-api`, normalization and an event
exporter. Application instrumentation supplies Envoy decision evidence through OTLP.
CF and the CE own context retrieval. See the
[SCOPE integration](dependencies.md#scope-cognition-fabric-integration).

## OXP

Former name of [SCOPE](#scope). Historical records retain this name. Selected
configuration keys, CLI/Helm aliases and persistence identities remain compatible;
the API service name has changed to `ioc-analytics-api`.

## Request log

See Audit record and docs/specs/request-log.md. It describes mediated items only and cannot prove the absence of bypassed traffic.

## SHADI

Historical upstream Rust tooling used by the removed sender-host flavor. [ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md) retires its proxy integration and links pinned historical contracts. `shadi` is not a valid adapter selection.

## Sidecar

Deployment placement beside a workload, and the December release name for the Kubernetes/Envoy flavor (ADR 0045). The implemented ioc-sidecar-core is a shared library loaded by Envoy, not an independent server process.

## SLIM

External messaging transport formerly used by the retired proxy relay and sender hosts. Not supported by the current Envoy/OpenShell adapters.

## SLIM channel

Historical SLIM group communication context; not a current proxy integration.

## SLIM mediation endpoint

Historical name for AgentBridge; see ADR 0021. Old ADR filenames remain stable.

## SLIMRPC

RPC over SLIM used by the retired A2A relay design. The subsequent SHADi and native MCP sender integrations are also removed under ADR 0051.

## Standalone proxy

Historical non-Envoy HTTP mediation implementation planned for the proxy-owned supervisor; ADR 0045 replaces that path with OpenShell middleware. Not an implemented command on main.

## Supervisor middleware

OpenShell RFC 0009 extension point (`openshell.middleware.v1`). Before forwarding an admitted HTTP/1.x egress request, the supervisor calls registered middleware and enforces its allow/deny result, failing closed by default. HTTP/2/gRPC, post-upgrade WebSocket frames, `tls: skip` and opaque TLS are not inspected.

## Trace correlation

Linking events by trace identity. It is distinct from exact-item identity, trace export and content delivery to a CE.

## traceparent

W3C trace context header. The Go filter preserves/creates it and the Rust extension creates a missing header; neither fact establishes CF ingestion.

## Tracing contract

Deferred ioc.cf.tracing.v1 target. Historical draft PR #294 closed without merge; no current proxy emitter implements it.

## Trajectory

Fabric-owned reconstruction of related interactions. The proxy does not fetch trajectories on the enforcement path.

## Wasm injector

Implemented Rust Envoy extension with legacy missing-header injection and preserve mode for operator-managed Istio chains. It neither calls CF nor applies policy nor emits audit evidence.

## White-box

An instrumented application. Full application-versus-proxy trace production remains deferred; instrumentation does not itself prove enforcement coverage.

## `ioc.cf.enforcement.v1`

Published CF Enforcement contract; see the enforcement-contract specification for shipped fields and proposed extensions.

## `ioc.cf.tracing.v1`

Deferred CF Tracing contract target; do not render it as a current runtime dependency.
