# Glossary

Project terminology. Current behavior is defined in the [architecture](architecture.md) and
[specifications](specs/README.md); historical ADR wording does not override those descriptions.

## IoC Enforcement Proxy

The public project name. Its adapters apply CF dispositions and send evidence to CFN;
its installation controllers configure supported workloads. The generic setup helper is
packaged as `ioc-scaling` (`ioc_scaling` in Python). Legacy technical identifiers are
explained in the [naming convention](README.md#project-naming).

## A2A

Agent-to-agent protocol. The AgentBridge sender hosts authorize A2A before direct point-to-point SLIM sends. MCP is a separate native JSON-RPC-over-SLIM profile; neither profile establishes L9 group support.

## AI Agent Pod

Kubernetes workload placement containing an agent and potentially an injected proxy. The trusted AgentBridge sender hosts can be deployed separately; not every flavor lives inside an agent pod.

## ADR

Architecture Decision Record. Proposed, Accepted and Superseded describe decision lifecycle, independently of implementation and runtime evidence.

## AgentBridge

The proxy's agent-to-agent flavor. For December, ADR 0045 runs AgentBridge agents in OpenShell sandboxes and authorizes their A2A/MCP calls over HTTP/1.x through the OpenShell middleware adapter. The SHADi sender-authorization implementation, postponed to a later release, has trusted hosts invoke the shared Go CF core before configured A2A sends, then communicate directly over SLIM. ADR 0041 replaces the historical middle relay and retires its native MCP enforcement. Distinct from AGNTCY's separately named agentbridge. ADR 0039 accepted the former relay's MLS termination boundary on the owner's review, without independent review; production MLS and bypass qualification remain separate requirements.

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

## Area

A portfolio grouping under a BHAG. This project's Area is **Cognition Fabric for Scaling**, shared
with the [CF](#cf) and [SCOPE](#scope) T3s.

## Audit record

Proxy-produced evidence, delivered asynchronously through a bounded volatile queue directly to CFN. CFN owns persistence and read access; the proxy has no database, local readback API or UI (ADR 0047). Direct delivery is implemented for Envoy, SHADi and OpenShell; named local OpenShell campaigns establish scoped evidence; release qualification (`hck.2`) and production qualification remain open. Delivery is best effort; both allow and block records can be lost. See the [request-log specification](specs/request-log.md).

## BFF

Former proxy backend-for-frontend and audit/settings APIs, removed under ADR 0047. The OSS
proxy has no BFF or frontend. The separate NOA application UI remains.

## BHAG

Big Hairy Audacious Goal. The top level of the portfolio: BHAG › Areas › T3s. This project's BHAG
is [IoC](#ioc).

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

Fabric-side acceptance/indexing of content or events. The proxy does not implement the
deferred CF tracing RPC. It does append audit records directly to CFN; optional Envoy
boundary routes publish proposed-activity spans through OTLP before CF evaluation.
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
not this T3's to answer — retired 2026-07-30.

## Cognitive Governance

The IoC area concerned with guardrails: *"cognition engines act as either accelerators that speed
up collective problem-solving, or guardrails that enforce compliance, safety, and constraints."*
Known internally as [GATS](#gats).

## Cognitive observability

Observing agent interactions and their context. Current proxy evidence is its best-effort audit
record and trace identity; full event/trajectory export to CF remains deferred.

## Container supervisor

Historical target for a proxy-owned Go PID-1 process using transparent netns redirection (ADR 0017). ADR 0045 replaces it with OpenShell's supervisor and its egress middleware hook; no proxy-owned supervisor will be built.

## Containment layer

Optional SHADI-based reach restriction for sandboxed workers, distinct from sender authorization. It does not create a CF disposition or mediation record and adds no enforcement coverage. NOA does not qualify general containment.

## Delegation vs transparent interception

Delegation changes client routing/configuration; transparent interception changes deployment
routing. Current paths differ: Compose Envoy rewrites configured destinations, Istio redirects
selected workload traffic, and OpenShell owns sandbox egress. The SHADi host authorizes sends
before direct SLIM transport. See [traffic paths](specs/traffic-paths.md) for each boundary.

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

Historical target catalog in ADR 0007. Distinguish actual adapters from infrastructure and supporting signals; the catalog is not six implemented enforcement paths.

## eBPF

The NOA demos use a scoped namespace MCP ingress guard with a one-shot privileged loader.
It provides packet isolation, not CF decisions. Host tracing loaders/propagators remain retired;
passive consumption of externally produced signals is separately deferred.

## eBPF propagator

Retired proxy component under ADR 0018. Not a current command, DaemonSet or implementation task.

## Enforcement contract

CF-owned ioc.cf.enforcement.v1 GetDisposition, currently reference-only. Pre-decision evidence and exact call/session binding are confirmed complete. Workspace is no longer a pending agreement; configurable timeout and NOA measurements were accepted by Rafael on 2026-10-28 (`2my.6` closed). Proposed response enrichment and production release qualification remain open. Direct CFN audit delivery, including OpenShell middleware variants, is implemented for Envoy, SHADi and OpenShell.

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

Portfolio governance capability relying on CF/CE decisions and an in-path enforcement mechanism.

## Gray-box

Mixed-control deployment where only some agents or paths can be configured/instrumented. Coverage and trust boundaries must be stated per path.

## Hierarchical name

SLIM address rendered as an org/namespace/app triple. A free-text demo label does not establish a valid name or authenticated peer identity.

## Hosted AgentBridge

Deferred cooperative integration mode inside AGNTCY agentbridge, contingent on a supported seam. Go relay feasibility does not prove this mode works.

## Inject

Deferred disposition adding explicitly attributed fabric-origin messages. No current adapter implements it.

## Interceptor SDK

Unscheduled cooperative in-process mediation target, distinct from an OpenTelemetry SDK. No implementation or quickstart exists in sdk/.

## IoC

Internet of Cognition. The BHAG this project belongs to. Its core is the [L9](#l9) protocol working
with [SCOPE](#scope).

## L7

Application-layer transport visibility; it does not imply L9 semantic interpretation.

## L9

Portfolio message/interaction semantics owned by the L9 team. Generic HTTP route selection is not proof of L9 parsing or whole-episode enforcement.

## Local 403

HTTP denial generated by Envoy for a CF block or fail-closed CF failure; audit distinguishes the two. Unsupported dispositions use explicit failure instead.

## MLS

Message Layer Security used by SLIM sessions. ADR 0039 records the historical relay termination trade. Current SHADi hosts authorize before direct peer transport under ADR 0041; production MLS, credential custody and bypass guarantees still require qualification.

## MAS

Multi-Agent System. The system the proxy protects. Used both for the whole system and for the agent
cluster inside it. IoC targets *"both personal and enterprise MAS applications, distributed and
gray-box scenarios."*

## MAS-Lab

A Core-area environment for exercising multi-agent systems; the venue where this proxy's charter
KPIs are measured (ADR 0040).

## MCP

Model Context Protocol. The experimental native MCP sender authorizes `tools/call` through a pinned, unmerged `slim-mcp-rust` fork and the shared Go verifier. Initialization/discovery are ungoverned. See the [native host contract](../crates/ioc-slim-mcp-host/README.md); A2A evidence does not establish MCP compatibility or production qualification.

## Market Making / Market Serving

The portfolio's delivery windows: **Market Making** (~9+ months out, the Why/What) and **Market
Serving** (~6 months out, the How/When). This T3 is Market Making.

## Mediation

Holding a supported interaction, requesting CF disposition, applying it before upstream execution and producing final evidence.

## Mediation adapter

Transport-specific arrival, identity resolution, forwarding/denial and lifecycle around the shared Go core. Named targets: Envoy, AgentBridge and supervisor; ADR 0045 fills the supervisor slot with OpenShell middleware.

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
canonical identities, profiles, physical bindings and activation leases. Docker supports Envoy,
SHADi and OpenShell; Kubernetes supports Istio Envoy, SHADi and native OpenShell through Agent Sandbox. Scoped local qualification is
documented; production and release qualification remain separate. Adapters share the Go mediation
core in process and deliver audit records directly to CFN; there is no separate audit service. See [automatic setup](specs/adapter-setup.md).

## Optionality

A charter section: the plausible graduation paths that may emerge from the work.

## SCOPE

[Observability project](https://github.com/ioc-project/scope), formerly OXP.
The managed CF integration deploys `ioc-analytics-api`, normalization and an event
exporter. The proxy can publish optional Envoy boundary telemetry to a configured
OTLP endpoint; CF and the CE own context retrieval. See the
[SCOPE integration](dependencies.md#scope-cognition-fabric-integration).

## OXP

Former name of [SCOPE](#scope). Historical records retain this name. Selected
configuration keys, CLI/Helm aliases and persistence identities remain compatible;
the API service name has changed to `ioc-analytics-api`.

## Request log

See Audit record and docs/specs/request-log.md. It describes mediated items only and cannot prove the absence of bypassed traffic.

## SHADI

Upstream Rust host tooling whose sender verifier hook gates the SHADi A2A path, implemented on main and postponed from the December release by ADR 0045. Hosts can also run sandboxed stdio workers; NOA does not qualify general filesystem/network containment. See the [sender boundary](specs/shadi-verifier.md#limits-and-verification).

## Sidecar

Deployment placement beside a workload, and the December release name for the Kubernetes/Envoy flavor (ADR 0045). The implemented ioc-sidecar-core is a shared library loaded by Envoy, not an independent server process.

## SLIM

External messaging transport used by the AgentBridge target. Versioned session/MLS/interoperability evidence is required; source investigations are not timeless guarantees.

## SLIM channel

Group communication context, deferred beyond the point-to-point integration profile.

## SLIM mediation endpoint

Historical name for AgentBridge; see ADR 0021. Old ADR filenames remain stable.

## SLIMRPC

RPC over SLIM used by the retired A2A relay design. Current trusted SHADi hosts authorize sends before direct SLIM transport; the native MCP sender has a separate transport and dependency contract.

## Standalone proxy

Historical non-Envoy HTTP mediation implementation planned for the proxy-owned supervisor; ADR 0045 replaces that path with OpenShell middleware. Not an implemented command on main.

## Supervisor middleware

OpenShell RFC 0009 extension point (`openshell.middleware.v1`). Before forwarding an admitted HTTP/1.x egress request, the supervisor calls registered middleware and enforces its allow/deny result, failing closed by default. HTTP/2/gRPC, post-upgrade WebSocket frames, `tls: skip` and opaque TLS are not inspected.

## T3

Tiny Team with Tokens. A 1–5 person team amplified by models and agents; the portfolio's unit of
delivery. This project is the **Enforcement Proxy** T3.

## TOME

Total Organization Memory Engine. The derived source of truth — a living wiki an agent keeps
current. It ingests this repo through [`../.tome/wiki.md`](../.tome/wiki.md), reading files over
GitHub only.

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
