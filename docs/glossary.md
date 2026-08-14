# Glossary

<!-- kind: source · source of truth: GitHub (this file) -->

Terms a new teammate on **this** project needs. **One `##` heading per term** — TOME maps each
heading to its own `glossary/<slug>.md` wiki entry, so the structure matters. Acronyms carry their
expansion on the first line. Terms still under discussion link to
[`discussions.md`](discussions.md).

---

## A2A

Agent-to-agent communication. One of the five in-scope MAS traffic paths.

## AI Agent Pod

The deployment unit the proxy lives in: an agent workload — **with an SDK or entirely unchanged** —
plus the [Enforcement Proxy sidecar](#enforcement-proxy) beside it, carrying the Envoy Go HTTP
filter, the [Wasm injector](#wasm-injector), and eBPF/Envoy trace propagation. The proxy is *in the
pod*, not inside the fabric: [CF](#cf) is a peer T3 reached over the proxy's two outbound contracts.
Traffic reaches it [transparently or by delegation](#delegation-vs-transparent-interception).

## ADR

Architecture Decision Record. The numbered files in [`decisions/`](decisions/README.md), each with
`Status` / `Context` / `Decision` / `Consequences`. Indexed alongside pending decisions in
[`decision-log.md`](decision-log.md).

## Active Cognition Fabric APIs

The middle tier of the fabric's API ladder. *"Allows CEs to engage directly with the MAS and its
tools"* — wire labels are `Messages to/from MAS` and `(Read-only) Tool Calling`. A CE on this tier
can talk to the MAS but cannot change what it does. Named consumers: the fact-checking CE and the
Interrogation for Detective Agent CE. Does **not** require the proxy in-path. Compare
[Enforcing Cognition Fabric APIs](#enforcing-cognition-fabric-apis) and
[Analytics Cognition Fabric APIs](#analytics-cognition-fabric-apis).

## Actor

An [L9](#l9) group participant with a **transport-level identity** — one of the four things L9
requires of any transport it runs on. On [SLIM](#slim) the identity is the app's
[hierarchical name](#hierarchical-name), authenticated by SPIRE workload identity in production. The
L9 `actor` field is also what marks an [injected](#inject) message as fabric-origin rather than
something an agent said.

## Aggregator

The operator's cluster-wide API exposing captured audit records across workloads.

## Analytics Cognition Fabric APIs

The read-only tier of the fabric's API ladder. *"These APIs are exposing the observability data but
do not allow to interfere with the MAS. CEs consume them for a pure analytics purpose."* Named
consumers: Security Detections and CASA. Exchanges `Query` / `Notify` with
[CF ingestion](#cf-ingestion), which is where the observability data the tier exposes comes from.

## Area

A portfolio grouping under a BHAG. This project's Area is **Cognition Fabric for Scaling**, shared
with the [CF](#cf) and [OXP](#oxp) T3s.

## Audit record

See [request log](#request-log).

## BFF

Backend-for-frontend. The tier that adapts captured records, metrics, and traces for the explorer
UI.

## BHAG

Big Hairy Audacious Goal. The top level of the portfolio: BHAG › Areas › T3s. This project's BHAG
is [IoC](#ioc).

## Beads

The issue tracker holding the roadmap and all tasks, driven by the `bd` CLI. The local
[Dolt](#dolt) database is the source of truth; `.beads/issues.jsonl` is a passive export — and it
is the *only* Beads artifact a GitHub-only consumer such as the TOME ingest agent can read.

## Black-box

An operating model in which the MAS application is **neither owned nor instrumented**. The proxy
propagates and emits traces to [CF ingestion](#cf-ingestion) itself, through
[eBPF](#ebpf-propagator) or [Envoy](#envoy) filters, so enforcement needs only a deployment change.
This is IoC's target case
and the project's main adoption lever. See
[ADR 0008](decisions/0008-white-box-and-black-box-operating-models.md). Contrast
[white-box](#white-box).

## Blast radius

A charter section: the consequence of success, failure, or being wrong. For this project it is
widened by `modify` and `inject`, which can silently alter an agent conversation.

## Bypass / non-bypassability

A workload that can route around the proxy is **not enforced**. Ensuring it cannot is a first-order
concern and currently out of charter scope — see `ioc-scaling-enforcement-proxy-4fo`. The
[SLIM mediation endpoint](#slim-mediation-endpoint) is the partial exception: there, reaching a
governed channel requires an invitation from the channel manager and a route from the controller,
both operator-run, so bypass is an admission decision rather than a network question.

## CASA CE

A governance Cognition Engine providing guardrails. Consumes both the Analytics and Enforcing
tiers, so it is one of the two named consumers blocked on this proxy. A related **CASA SLM** (small
language model) exists in the portfolio.

## CE

Cognition Engine. A standalone gRPC service that acts either as an **accelerator** (speeds
collective problem-solving) or a **guardrail** (enforces compliance, safety, constraints). CEs
*"can use any set of the available fabric APIs to achieve their goal."* See
[ADR 0004](decisions/0004-cognition-engine-is-an-out-of-process-grpc-service.md).

**The proxy never dials a CE.** It calls CF over the
[Enforcement contract](#enforcement-contract); CF selects, invokes and aggregates the CEs and
returns one [`Disposition`](#disposition)
([ADR 0015](decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). A CE
author generates against CF's contract, not this repo's.

## CF

Cognition Fabric. Two distinct uses, worth keeping straight:

1. **The fabric** — the distributive cognitive fabric of collective context graphs, memories,
   ontologies, knowledge graphs and beliefs. Its components include the
   [Cognition Store](#cognition-store), COGS CE, [OXP](#oxp), **Enforcement** (this proxy), and
   Interaction.
2. **The CF T3** — the peer team that builds the fabric itself, sharing our Area. The proxy
   **consumes signals** from CF.

Also appears as the `CF` in "Enforcing/Active/Analytics **CF** APIs". CF is the proxy's **only
contract counterparty**: both the [Enforcement contract](#enforcement-contract) and the
[Tracing contract](#tracing-contract) terminate there
([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)).

## CF ingestion

Where the proxy sends traces. The Cognition Fabric surface that **ingests** all MAS traces — LLM
traces, tool calls, user interactions, L9 interactions — and **reconstructs
[trajectories](#trajectory)** from them. The proxy emits here over the
[Tracing contract](#tracing-contract) in both operating models and does not reconstruct, store, or
query traces itself. It replaced [OXP](#oxp) as the destination on 2026-07-29 — see
[ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md) and
[`specs/tracing-contract.md`](specs/tracing-contract.md).

## Cilium

An eBPF-based Kubernetes networking data plane, and a **dedicated deployment flavor** for this
proxy: mediation and trace propagation as a property of the cluster data plane rather than a
per-workload sidecar. Whether it can mediate L7 L9 messages or only propagate traces is open — see
[`discussions.md`](discussions.md) and [ADR 0007](decisions/0007-deployment-flavors.md).

## COGS CE

A Cognition Engine associated with the Cognition Store and the fabric. Like every other
[CE](#ce) it is reached by **CF**, not by the proxy — its placement inside the fabric changes nothing
about the proxy's single outbound
[Enforcement contract](#enforcement-contract).

## Cognition Store

Where all CE results are stored. Offers APIs for CEs to `Publish` findings and to `Retrieve/Notify`
on other CEs' findings, so insights compound and *prior findings enrich the next submission*.

**The proxy does not read it.** `Publish` / `Retrieve-Notify` is a CE-side exchange inside
[CF](#cf); the proxy has only its two outbound contracts and no fabric read path. The former
question of which CF surface exposes the Store (`ioc-scaling-enforcement-proxy-ezb`) is therefore
not this T3's to answer — retired 2026-07-30.

## Cognitive Governance

The IoC area concerned with guardrails: *"cognition engines act as either accelerators that speed
up collective problem-solving, or guardrails that enforce compliance, safety, and constraints."*
Known internally as [GATS](#gats).

## Cognitive observability

Observing a MAS's cognitive communication — fed by trace correlation and the audit record, emitted to
[CF ingestion](#cf-ingestion), and consumed by the fabric and L9.

## Container supervisor

A [deployment flavor](#deployment-flavor) for MAS components packaged as Docker/OCI containers and
run **without Kubernetes**. A supervisor process runs as **PID 1 inside the agent's container**,
spawns and owns the agent process, and mediates its traffic. It costs an **image change rather than a
code change**, so the workload stays [black-box](#black-box) — unlike the
[interceptor SDK](#interceptor-sdk), which needs the application to import it — but it does require
the adopter to control the image. Owning PID 1 means owning the child's environment, lifetime, and
network namespace, which is what makes non-bypass enforceable rather than merely configured. One
binary regardless of the agent's language, so it carries none of the SDK's per-language cost. Whether
it intercepts by delegation or transparently is open — see
[ADR 0007](decisions/0007-deployment-flavors.md) and `ioc-scaling-enforcement-proxy-df5.1`.

## Delegation vs transparent interception

The two ways traffic reaches the proxy, and a first-class architecture dimension independent of the
[deployment flavor](#deployment-flavor): **delegation** routes through it on purpose, which requires a
configurable caller; **transparent** interception captures traffic beside the workload without the
caller targeting it, and is **required for [black-box](#black-box) MAS** whose agents cannot be
reconfigured.

## Detective Agent

The use case the architecture diagram is worked through. Its **Detective Investigations enforcement
layer** is a named consumer of the Enforcing tier, and an **Interrogation for Detective Agent CE**
consumes the Active tier.

## Disposition

**The core enforcement contract.** The verdict the [Enforcing Cognition Fabric APIs](#enforcing-cognition-fabric-apis)
return to the proxy for a submitted L9 message or tool call. One of **allow**, **block**,
**modify**, or **inject**. The proxy applies it and does not override it. Identical across all six
[deployment flavors](#deployment-flavor) — where a transport has no direct analogue of an HTTP
behaviour, the transport-native form is specified rather than improvised. See
[ADR 0001](decisions/0001-mediation-and-disposition-at-the-mas-boundary.md).

## Dolt

The versioned SQL database backing [Beads](#beads) (`bd dolt push` / `pull`).

## Deployment flavor

One of the six ways the proxy gets into the path, all implementing the same `Disposition`
contract: **sidecar + Envoy filter** (the Kubernetes default), **eBPF**, **[Cilium](#cilium)**, the
**[container supervisor](#container-supervisor)**, the **[interceptor SDK](#interceptor-sdk)**, and
the **[SLIM mediation endpoint](#slim-mediation-endpoint)**. The first five all mediate HTTP and
differ only in where they stand; the sixth mediates a different transport. See
[ADR 0007](decisions/0007-deployment-flavors.md).

## eBPF propagator

A host component that propagates W3C trace context and discovers participating processes across MAS
workloads. Its role differs by [deployment flavor](#deployment-flavor): on the [sidecar](#sidecar)
flavor it is strictly **additive and optional** — the Envoy Go HTTP filter plus the
[Wasm injector](#wasm-injector) already satisfy mediation and black-box trace propagation on their
own, so an eBPF add-on there only deepens process discovery or autoinstruments agents the HTTP
filter alone misses, and the proxy must never fail to start or refuse to mediate for its absence, an
unsupported kernel, or insufficient privilege. On the [Cilium](#cilium) flavor an eBPF-based data
plane is the intended **load-bearing** interception mechanism in place of a per-workload sidecar —
but only as a **target**: whether it can also apply a [`Disposition`](#disposition), or only
propagate traces, is open (`ioc-scaling-enforcement-proxy-gxf`, spike
`ioc-scaling-enforcement-proxy-edg.1`). In neither role does it decide: where confirmed, applying a
disposition belongs to the mediating component itself — the Envoy filter, or Cilium's data plane if
`gxf` resolves that way — never to the eBPF propagator in isolation. See
[`architecture.md`](architecture.md#deployment-environments-constraints-and-degradation-modes) for
the full per-flavor breakdown,
[ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md), and
[ADR 0002](decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) (superseded on the
destination).

## Enforcement contract

One of the proxy's two contracts against [CF](#cf): the proxy submits a mediated L9 message or tool
call to the [Enforcing CF APIs](#enforcing-cognition-fabric-apis) and waits for a
[`Disposition`](#disposition). Request/response, on the live path. Wire form
[`ioc.cf.enforcement.v1`](#ioccfenforcementv1). Contrast the [Tracing contract](#tracing-contract). See
[`specs/enforcement-contract.md`](specs/enforcement-contract.md).

## Enforcement Proxy

This project. The **Enforcement** node of the Cognition Fabric, and the fabric's only in-path
component: it *"mediates all L9 conversations and tool calling, enable[s] blocking/amendment of L9
messages and tool calling through the Enforcing Cognition Fabric APIs."* It runs as a sidecar in the
[AI Agent Pod](#ai-agent-pod) and holds exactly two outbound contracts, both to [CF](#cf) — the
[Enforcement contract](#enforcement-contract) and the [Tracing contract](#tracing-contract) — with no
inbound contract and no fabric read path.

## Enforcing Cognition Fabric APIs

The top tier of the fabric's API ladder, and the reason this project exists. They *"allow to block
or modify tool calls, L9 messages or inject more messages in an L9 interaction. **They need the
enforcement proxy to be in-the-middle** of the agent interaction and have the ability to determine
what to do (block/modify)."* The only tier that can change what a MAS does, and the only one that
cannot exist without an in-path component. Named consumers: the Detective Investigations
enforcement layer and CASA. The message shapes are **not yet specified**
(`ioc-scaling-enforcement-proxy-2my`).

## Envoy

The proxy/filter runtime used by the default Kubernetes flavor. The enforcement filter runs as an
`envoy.filters.http.golang` Go filter (`.so`). A block is enacted as a local `403`. Envoy is a
data-path mechanism, **not** the source of a disposition.

## Explorer UI

The React app that renders audit records and cross-hop traces.

## GATS

The internal name for the IoC [Cognitive Governance](#cognitive-governance) area. The architecture
this project implements against is the *"GATS instantiation"* on the Cognition Fabric.

## Gray-box

A MAS whose agents cannot be fully designed or modified from scratch — e.g. composed across vendors
and organizations. IoC's stated target. Enforcement relies on interception rather than agent
cooperation, which is why the [black-box](#black-box) model matters.

## Hierarchical name

[SLIM](#slim)'s addressing scheme — an `organization / namespace / application` triple that the data
plane routes on without inspecting content. It is both the address and, once authenticated, the
[actor](#actor) identity. The proxy registers under one of its own, and steering traffic to that name
is what puts it in path.

## Inject

A [`Disposition`](#disposition) outcome: add one or more additional messages into an L9
interaction.

## Interceptor SDK

An in-process [deployment flavor](#deployment-flavor) that replaces the sidecar, Envoy filter, and
eBPF entirely — intended for development and testing, and positioned as the project's **adoption
accelerator** because it reduces a first encounter with enforcement to an import. Cooperative, so
it cannot cover gray-box MAS, and it costs one implementation per language. Distinct from the
[OpenTelemetry SDK](#opentelemetry-based-sdk) used for white-box instrumentation.

## IoC

Internet of Cognition. The BHAG this project belongs to. Its core is the [L9](#l9) protocol working
with [OXP](#oxp).

## L7

The application layer. The proxy mediates at HTTP/L7 today; TLS, `CONNECT`, and non-HTTP protocols
need explicit design.

## L9

The proposed IoC protocol for **semantic alignment and coordination** of a MAS on a shared intent,
*"with guaranteed performance building upon cognitive observability and real-time detection of
cognitive challenges."* Used adjectivally throughout the architecture: **L9 messages**, **L9
conversations**, **L9 interactions**. The **L9 interaction is the unit of governance** — you can
inject messages *into* one.

L9 is **transport-agnostic**, and names *"A2A over [SLIM](#slim)"* as its exemplar transport. It
requires four things of whatever carries it: reliable delivery to a group with per-participant
acknowledgement, causal ordering, groups whose mid-episode membership change aborts the episode, and
[actors](#actor) with a transport-level identity. That list is why SLIM is in scope and why an HTTP
path alone cannot express an L9 episode.

## Local 403

An Envoy-generated `403` reply returned when a `block` disposition is applied on an HTTP path, so
the upstream call never happens. It is the *HTTP* form of a denial; on [SLIM](#slim) the equivalent
is a structured SLIMRPC denial, a fabric-origin denial control message, or an L9 `commit` with
`subkind: abort`. What generalizes across transports is that a denial must be **explicit** — silent
non-delivery is not a `block`. See [`specs/slim-mediation.md`](specs/slim-mediation.md).

## MLS

Messaging Layer Security (RFC 9420). The group-key protocol [SLIM](#slim) uses to encrypt payloads
end-to-end at the session layer, independently of transport TLS. Its consequence for this project is
decisive: a proxy in a *network* position sees only metadata and ciphertext, which is why SLIM is
mediated by a terminating endpoint rather than an interception point
([ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md)).

## MAS

Multi-Agent System. The system the proxy protects. Used both for the whole system and for the agent
cluster inside it. IoC targets *"both personal and enterprise MAS applications, distributed and
gray-box scenarios."*

## MAS-Lab

A Core-area environment for exercising multi-agent systems; a candidate validation environment for
this proxy (`ioc-scaling-enforcement-proxy-40p`).

## MCP

Model Context Protocol. The protocol for agent↔tool/server calls; agent→MCP-server is one of the
five in-scope paths.

## Market Making / Market Serving

The portfolio's delivery windows: **Market Making** (~9+ months out, the Why/What) and **Market
Serving** (~6 months out, the How/When). This T3 is Market Making.

## Mediation

The proxy's core function: being in the path of an L9 conversation or tool call so the item is
available before it takes effect, submitting it to the Enforcing tier, and applying the returned
[`Disposition`](#disposition). Mediation is mechanism; the decision is the CE's.

## Moderator

The creator of a [SLIM channel](#slim-channel), and the only party able to invite or remove its
participants. A moderator may take part in the conversation or moderate without participating. The
[SLIM mediation endpoint](#slim-mediation-endpoint) moderates every governed channel, which is what
turns membership into admission control.

## Modify

A [`Disposition`](#disposition) outcome: the submitted item is amended, and the amended form is what
takes effect. Also called *amendment*. Its correctness is a first-order risk
(`ioc-scaling-enforcement-proxy-9fx`).

## Mycelium

The IoC reference implementation and playground; a candidate demo environment for this proxy
(`ioc-scaling-enforcement-proxy-40p`).

## OpenTelemetry-based SDK

The instrumentation a MAS application adopts in the [white-box](#white-box) model to emit traces
directly, without the proxy in the trace path. Its spans have to be mapped onto the
[Tracing contract](#tracing-contract) to reach [CF ingestion](#cf-ingestion); where that mapping
lives is open (`ioc-scaling-enforcement-proxy-4hf`). Observability instrumentation — **not** the
[interceptor SDK](#interceptor-sdk), which is a mediation data path.

## Operator

The Kubernetes operator that discovers MAS ports, injects sidecars, and serves the
[aggregator](#aggregator) API.

## Optionality

A charter section: the plausible graduation paths that may emerge from the work.

## OXP

The observability stack: **cognitive observability, integration & enrichment**. It *"collects all
traces from the MAS, including LLM traces, tool calls, user interactions, L9 interactions,
reconstructs [trajectories](#trajectory), builds basic (possibly semantic) metrics"* and *"makes
everything available to the CEs."* A peer T3 sharing our Area.

**The proxy does not emit to OXP.** Until 2026-07-29 it was the destination for propagated traces;
[ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md) moved ingestion and
trajectory reconstruction to [CF ingestion](#cf-ingestion), so OXP is an area peer with **no direct
interface to this T3** and is no longer one of its dependencies.

## Request log

The structured, auditable record produced per mediated interaction: trace ID, source, destination,
protocol or route, the submitted form, the `Disposition`, the applied form, and a block reason where
applicable. For a block it must show the upstream was never called. See
[`specs/request-log.md`](specs/request-log.md).

## Sidecar

The injected per-workload proxy, configured through Envoy `EnvoyFilter` and `WasmPlugin` resources.
The default Kubernetes deployment flavor.

## SLIM

Secure Low-Latency Interactive Messaging. An AGNTCY (Linux Foundation) messaging framework
positioned as the transport layer for agent protocols, and the project's first non-HTTP mediated
transport. Three parts: a **data plane** routing on [hierarchical names](#hierarchical-name), a
**session layer** offering point-to-point and group sessions with [MLS](#mls) end-to-end encryption,
and a **control plane** — a controller owning routes and subscriptions, and a channel manager owning
group creation and moderation. [L9](#l9) names *"A2A over SLIM"* as its exemplar transport, which is
why it is in scope. See [`specs/slim-mediation.md`](specs/slim-mediation.md).

## SLIM channel

A named SLIM group session. Every current participant receives every message published to it — which
is why joining a channel yields observation but **not** control, and why the proxy splits a governed
channel into per-agent sessions plus a republishing hub.

## SLIM mediation endpoint

The sixth [deployment flavor](#deployment-flavor): the proxy as a first-class SLIM application that
**terminates sessions on both sides** of a governed interaction and relays between them, running the
same mediate → submit → apply loop. It moderates the governed channels, so admission is decided by
SLIM's own control plane rather than by packet capture — a **strong**
[non-bypass](#bypass--non-bypassability) position, rated alongside the container supervisor rather
than above it (see [`architecture.md`](architecture.md#deployment-environments-constraints-and-degradation-modes)). Its cost is that governed traffic is
end-to-end encrypted between each agent and the enforcement domain rather than between the agents
themselves ([ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md)).

## SLIMRPC

SLIM's request/response transport, used by [A2A](#a2a) over SLIM and by [MCP](#mcp) over SLIM.
Because it carries a response, it is the one SLIM shape where `block` has a direct
[local 403](#local-403) analogue.

## Standalone proxy

A plain Go HTTP reverse-proxy data plane without Envoy. Originally a local-development convenience;
since ADR 0007 gained the [container supervisor](#container-supervisor) flavor it is also the
mediation core that flavor packages as a container entrypoint.

## T3

Tiny Team with Tokens. A 1–5 person team amplified by models and agents; the portfolio's unit of
delivery. This project is the **Enforcement Proxy** T3.

## TOME

Total Organization Memory Engine. The derived source of truth — a living wiki an agent keeps
current. It ingests this repo through [`../.tome/wiki.md`](../.tome/wiki.md), reading files over
GitHub only.

## Trace correlation

Following one request end-to-end across the five MAS paths by trace ID. The input
[CF ingestion](#cf-ingestion) needs to reconstruct trajectories.

## traceparent

The W3C Trace Context header carrying the trace ID used to correlate a request across MAS hops. See
[ADR 0003](decisions/0003-traceparent-propagation-in-scope.md).

## Tracing contract

One of the proxy's two contracts against [CF](#cf): the proxy **emits** correlated trace items for
every mediated interaction into [CF ingestion](#cf-ingestion) and expects nothing back but an
[`IngestAck`](#ioccftracingv1). **Emit-only**, off the live path, and identical in both operating
models. Wire form
[`ioc.cf.tracing.v1`](#ioccftracingv1). Contrast the [Enforcement contract](#enforcement-contract).
See [`specs/tracing-contract.md`](specs/tracing-contract.md) and
[ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md).

## Trajectory

The fabric's reconstruction of a full interaction from individual traces — the semantic unit above a
single trace. Trajectories are what let a `Disposition` be about a conversation rather than an
isolated message. Built by [CF ingestion](#cf-ingestion) from what the proxy emits, and **consumed by
the [CEs](#ce), not by the proxy**: CF attaches trajectory context to the submitted item before a CE
sees it, which is why the proxy needs no read path and pays no trajectory-lookup latency on the live
path (settles `ioc-scaling-enforcement-proxy-m5z`, 2026-07-30).

## Wasm injector

A Rust `proxy-wasm` Envoy plugin that injects a missing `traceparent` at the AUTHN phase. Part of
the black-box trace path into [CF ingestion](#cf-ingestion); it does not apply a disposition.

## White-box

An operating model in which the MAS application is **owned and instrumented**, emitting through an
[OpenTelemetry-based SDK](#opentelemetry-based-sdk) whose spans reach
[CF ingestion](#cf-ingestion). Richest semantics — tool names, arguments, intent — at the cost of a
code change in every agent. See
[ADR 0008](decisions/0008-white-box-and-black-box-operating-models.md). Contrast
[black-box](#black-box).

## `ioc.cf.enforcement.v1`

The versioned gRPC contract **the proxy calls CF over** — service `Enforcement`, with
`GetDisposition` (submit by reference, returns the `Disposition`) and `GetInfo` (capabilities) — the
wire form beneath the Enforcing tier and of the
[Enforcement contract](#enforcement-contract). **CF**, not the proxy, calls the
[Cognition Engines](#ce) behind it
([ADR 0015](decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). Renamed from
`ioc.ce.v1` by
[ADR 0014](decisions/0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md). See
[`specs/enforcement-contract.md`](specs/enforcement-contract.md).

## `ioc.cf.tracing.v1`

The versioned gRPC contract the proxy emits over — `Ingest(stream TraceItem)` returning `IngestAck`,
plus `GetInfo` for ingestion capabilities — the wire form of the
[Tracing contract](#tracing-contract) into [CF ingestion](#cf-ingestion). Deliberately shaped like
[`ioc.cf.enforcement.v1`](#ioccfenforcementv1) so both are learned once. Not OTLP. See
[`specs/tracing-contract.md`](specs/tracing-contract.md).
