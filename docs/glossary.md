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

## AgentBridge

The SLIM [mediation adapter](#mediation-adapter), and since
[ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) the **default
[deployment flavor](#deployment-flavor)** and December's lead deliverable. The proxy as a first-class
SLIM application that **terminates sessions on both sides** of a governed interaction and relays
between them, running the same mediate → submit → apply loop as every other flavor. It moderates the
governed channels, so admission is decided by SLIM's own control plane rather than by packet capture —
a [non-bypass](#bypass--non-bypassability) position that is **strong in design and contingent in
fact**, since [ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md) could not find
the SLIM subscription ACL it rests on shipped (`-t5u`); **mediation is unaffected, only the rating is**
(see
[`architecture.md`](architecture.md#deployment-environments-constraints-and-degradation-modes)).
*Corrected 2026-09-04: this read "rated alongside the container supervisor rather than above it",
which stopped being true when 0025 landed — the **supervisor** is now strong **unconditionally**
(owning PID 1 needs nobody's confirmation) while this one is contingent, so the two are no longer
rated alike.* Its cost is that governed traffic is end-to-end
encrypted between each agent and the enforcement domain rather than between the agents themselves
([ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md)).

**Two modes** since [ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md): the
**relay** described above, which is the default and December's bar, and the
[Hosted AgentBridge](#hosted-agentbridge), a target after December. Read every other AgentBridge
claim in the documentation set — the default-flavor claim included — as referring to the **relay**.

It is the only adapter with a **declared** arrival mode: the peer's name resolves to the bridge, so it
has an identity in SLIM's own namespace. The other two are
[transparent](#delegation-vs-transparent-interception). That is the test
[ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md) uses to fix how
far the name extends — it is not generalized to the Envoy or supervisor adapters, because on
Kubernetes the agent must *not* have to address the mediator.

**Called the [SLIM mediation endpoint](#slim-mediation-endpoint) until 2026-08-31.** The name comes
from IoC-BHAG ADR 0002, which named the Agent Bridge as an enforcement point and identified this
component as its SLIM leg.

**Not to be confused with SHADI's `agentbridge`** — see
[SHADI](#shadi). Theirs is per-agent and publishes an agent *onto* SLIM as an A2A service; ours is
per-domain and sits *in* the path applying a [`Disposition`](#disposition). Theirs is a subject of
policy; ours applies it. Where ambiguity is possible, write *the AgentBridge* for ours and *SHADI's
`agentbridge`* for theirs.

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
[AgentBridge](#agentbridge) is the partial exception: there, reaching a governed channel requires an
invitation from the channel manager and a route from the controller, both operator-run, so bypass is
an admission decision rather than a network question.

The [containment layer](#containment-layer) is **not** an answer to this. It bounds where an
unmediated call can go; it does not make the call mediated. Containment and bypass prevention are
adjacent and not the same thing.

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
binary regardless of the agent's language, so it carries none of the SDK's per-language cost. Its
[mediation adapter](#mediation-adapter) is the **supervisor adapter**. **It intercepts transparently
and only transparently** — a redirect inside the container's own network namespace; the delegated
env-var mode does not ship at all, so where a host refuses the added capability the flavor is
*unavailable* rather than weakened
([ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md), 2026-08-28,
closing `ioc-scaling-enforcement-proxy-df5.1` — this entry described the question as open until
2026-08-31).

## Containment layer

An **optional** component beside the [AgentBridge](#agentbridge): a kernel-enforced egress
allow-list plus a single userspace exit gate. Off by default, and the AgentBridge flavor is complete
without it ([ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)) —
**verified**, not assumed, since a first-class SLIM application mediates with SLIM alone
([ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md)). It is **mandatory in the
[Hosted AgentBridge](#hosted-agentbridge) mode**, by [SHADI](#shadi)'s constraint rather than ours.

**It contains; it does not mediate** — and that distinction is the whole of it. Mediation sees the
item, asks CF, applies a [`Disposition`](#disposition) and writes an [audit record](#audit-record).
Containment sees a destination name and a port, checks a list, and writes nothing per item. It never
terminates TLS, so it does **not** widen any coverage boundary: the agent-to-LLM leg
[ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) declared
uncovered stays uncovered and stays uncounted. What changes is that the leg is no longer
*unconstrained*.

First implementation: [SHADI](#shadi)'s `shadi_sandbox`, which confines the child's outbound TCP to
one loopback SOCKS5 port (Landlock on Linux, Seatbelt on macOS) and allow-lists by **DNS name before
resolution**, patchable at runtime. Its limits are part of the definition: **TCP only** (UDP is
unfiltered), and **bypassable on Windows**, which has no unprivileged kernel equivalent.

Distinct from [bypass / non-bypassability](#bypass--non-bypassability): containment bounds the
[blast radius](#blast-radius) of an unmediated call, it does not make that call mediated.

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
contract: the **[AgentBridge](#agentbridge)** (the default since
[ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md)), **sidecar + Envoy filter**
(serving Kubernetes, the primary production substrate), the
**[container supervisor](#container-supervisor)**, **[Cilium](#cilium)**, **[eBPF](#ebpf)**, and the
**[interceptor SDK](#interceptor-sdk)**. Five of the six mediate HTTP and differ only in where they
stand; the AgentBridge mediates a different transport.

**The six are not six equal things.** Three have a named [mediation adapter](#mediation-adapter), two
have a deferred one, and **eBPF has none and no way to apply a `Disposition`** — five adapter slots
for six flavors, for the reason set out in
[`architecture.md`](architecture.md#six-flavors-five-adapter-slots--and-the-arithmetic-is-deliberate).

**A flavor is a [mediation adapter](#mediation-adapter) plus a deployment story** — not a separate
architecture. Selection follows from substrate rather than from preference: Kubernetes takes the Envoy
filter adapter, a containerized MAS without Kubernetes takes the supervisor adapter, a MAS on SLIM
takes the AgentBridge. See [ADR 0007](decisions/0007-deployment-flavors.md) and
[ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md).

## eBPF

*(As a [deployment flavor](#deployment-flavor). For the trace component see
[eBPF propagator](#ebpf-propagator).)*

The sixth flavor in [ADR 0007](decisions/0007-deployment-flavors.md)'s table — "Kubernetes clusters
where sidecar injection is unwanted" — and **the only one with no definition beyond that row, no
[mediation adapter](#mediation-adapter), and no way to apply a `Disposition`.** Added here 2026-09-04
because it was the only one of the six without a glossary entry, which is itself the symptom.

Three things are true of it at once, and they are not in tension:

- **It remains one of the six.** ADR 0016 declined to promote or demote it, on the grounds that
  promoting it would make the black-box trace path look like a mediation position it is not.
- **It is not a mediation position.** Pure host-level eBPF interception has no analogue of Envoy's
  [local 403](#local-403), so "sidecar injection unwanted" is handled as a **degradation case under
  the [sidecar](#sidecar) flavor** (no Cilium in the cluster) or as the **[Cilium](#cilium) flavor's
  target** (Cilium in the cluster). [`architecture.md`](architecture.md) accordingly groups the six
  flavors into five headings and gives eBPF no row in its comparison table.
- **The proxy does not even load it.** Since
  [ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) eBPF signal is
  **consumed, never loaded** — no privileged DaemonSet, no `CAP_BPF`, no kernel-version matrix — and
  eBPF is **never a precondition** for mediation to start or continue. That decision also removed the
  eBPF trace path from December, because propagation requires a loaded program and has no passive form.

So the honest reading: eBPF is a *source of enrichment* the proxy may read where a cluster already
produces it, carried in the flavor enumeration for historical continuity. Where an adopter wants
enforcement without a sidecar, the answer is Cilium or nothing — not this row.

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

The proxy/filter runtime used by the Kubernetes flavor, which serves the primary production
substrate but is no longer the *default* flavor ([ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md)).
The enforcement filter runs as an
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

## Hosted AgentBridge

The [AgentBridge](#agentbridge)'s second **mediation mode**, a target after December
([ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)). Instead of terminating two
SLIM sessions and relaying, the mediation core runs **in-process inside AGNTCY's `agentbridge`** at
its `RequestHandler` / `AgentExecutor` seam — above [MLS](#mls), where the plaintext the hosting
endpoint already holds is. Its arrival is neither **declared** nor
[transparent](#delegation-vs-transparent-interception) but **hosted**: nothing is redirected and no
name resolves to the mediator.

**What it buys** is the one thing the relay cannot: it does not terminate MLS, so the confidentiality
trade — governed traffic encrypted to the enforcement domain rather than between agents — does not
arise. **What it costs** is that it is **cooperative**, so [non-bypassability](#bypass--non-bypassability)
is *none by design*, as for the [interceptor SDK](#interceptor-sdk), and coverage is **per agent**
rather than per enforcement domain.

Two things follow that are easy to get wrong. The [containment layer](#containment-layer) is
**mandatory** here rather than optional — [SHADI](#shadi)'s `agentbridge` refuses to start outside a
SHADI sandbox, so that is the counterparty's constraint and not an enforcement requirement of ours.
And it is **not buildable today**: the seam is a private struct in a binary crate, so this waits on
AGNTCY publishing it (`P11`, `-02j.8`).

Distinct from [ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md)'s **rejected** data-plane
hook, and the difference is position: that hook sits in a routing node *below* MLS, where only
metadata enforcement is reachable; this one sits inside a session endpoint *above* it.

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
[`Disposition`](#disposition). Mediation is mechanism; the decision is the CE's. Contrast the
[containment layer](#containment-layer), which constrains where traffic may go without seeing what it
carries.

## Mediation adapter

**The only per-flavor component** ([ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)).
It does exactly two things a flavor cannot share: it terminates **how traffic arrives**, and it
expresses **`block` in the local transport** — a [local 403](#local-403) in Envoy, and on SLIM the
transport-native forms in [`specs/slim-mediation.md`](specs/slim-mediation.md), where **silent
non-delivery is explicitly not an implementation of `block`**: the publish case is non-republication
*plus* a fabric-origin denial to the sender. *Read "bus-native non-delivery on SLIM" here until
2026-09-04 — it invited exactly the silent drop that spec forbids.* **The supervisor's form is
unspecified**: this entry said *a refused listener* while
[`architecture.md`](architecture.md#3-container-runtime--supervisor-adapter-non-kubernetes) says a
403-analogue *via the standalone proxy*. Those are different mechanisms and neither is specified —
treat it as open rather than settled.

Three **named** instances: the **Envoy filter adapter**, the
**supervisor adapter**, and the **[AgentBridge](#agentbridge)**; the Cilium adapter and the
[interceptor SDK](#interceptor-sdk) are the two remaining slots. That is **five slots for six
flavors** — **[eBPF](#ebpf) has no adapter**, and needs none, because there is no established way for
host-level eBPF alone to apply a `Disposition`
([`architecture.md`](architecture.md#six-flavors-five-adapter-slots--and-the-arithmetic-is-deliberate)).

Everything else is one implementation shared by every deployment — the mediation core
(buffer → submit → apply → record → emit), the Enforcement client, the
[audit record](#audit-record) writer, and, conditional on the *operating model* rather than the
flavor, the tracing emitter and [`traceparent`](#traceparent) handling. Generalizes the term "filter
adapter", which named only the Envoy instance.

This is what bounds `ioc-scaling-enforcement-proxy-8pu`: if the adapter is the only per-flavor part
then duplicate mediation logic has exactly one place it can appear.

## Moderator

The creator of a [SLIM channel](#slim-channel), and the only party able to invite or remove its
participants. A moderator may take part in the conversation or moderate without participating. The
[AgentBridge](#agentbridge) moderates every governed channel, which is what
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

## SHADI

Secure Host for Agentic AI Dynamic Instantiation — an AGNTCY secure runtime for AI agents
(`github.com/agntcy/shadi`, Apache-2.0, Rust), combining identity verification, gated secret access,
OS-level sandboxing, encrypted local memory, and SLIM messaging.

We use one part of it today: `shadi_sandbox`, as the first implementation of the
[containment layer](#containment-layer)
([ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)). We do **not**
take its secrets layer, its encrypted memory, or its gated secret delivery. Because SHADI is AGNTCY,
it shares the counterparty this project already depends on for [SLIM](#slim) — dependency `P9`, and
the engagement `ioc-scaling-enforcement-proxy-8gt` — rather than adding a second external one.

**SHADI also ships a component called `agentbridge`**, and it is *not* our
[AgentBridge](#agentbridge). Theirs is a per-agent interconnect that publishes a coding CLI onto SLIM
as an [A2A](#a2a) service and coordinates handoffs; ours is a per-domain mediator that applies a
[`Disposition`](#disposition). Theirs is a subject of policy — it refuses to start outside a SHADI
sandbox; ours applies policy.

**That separation partly collapses in one mode.** The [Hosted AgentBridge](#hosted-agentbridge)
([ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)) runs our mediation core
*inside* their `agentbridge`, which makes their component both the subject of policy and the place
policy is applied — and makes the sandbox a precondition rather than an option. It needs a second
thing from SHADI that they do not publish today: the `RequestHandler` / `AgentExecutor` seam as a
stable extension point (dependency `P11`). After December, and off the critical path.

## Sidecar

The injected per-workload proxy, configured through Envoy `EnvoyFilter` and `WasmPlugin` resources.
Carries the **Envoy filter adapter** ([mediation adapter](#mediation-adapter)) and serves Kubernetes,
**the primary production substrate**. It was *the default* deployment flavor until 2026-08-31, when
[ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) moved defaulthood to the
[AgentBridge](#agentbridge); the two claims were always separable.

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

**Retired name.** Kept per *retire, don't delete*, because six months of decisions use it. Since
2026-08-31 this component is the **[AgentBridge](#agentbridge)**
([ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)). Read it as
that wherever it appears in [ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md), 0016 or
0019, which keep their filenames and their text.

## SLIMRPC

SLIM's request/response transport, used by [A2A](#a2a) over SLIM and by [MCP](#mcp) over SLIM.
Because it carries a response, it is the one SLIM shape where `block` has a direct
[local 403](#local-403) analogue.

## Standalone proxy

An HTTP reverse-proxy data plane without Envoy. Originally a local-development convenience; since
ADR 0007 gained the [container supervisor](#container-supervisor) flavor it is also the mediation core
that flavor packages as a container entrypoint, reached through the **supervisor adapter**
([ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)).

**It is written in Rust** — the same language as the mediation core and the other two mediation
adapters ([ADR 0028](decisions/0028-rust-is-the-data-plane-language.md), 2026-09-07), which matches
the supervisor's observation prototype. *This entry said "a plain **Go** HTTP reverse-proxy" until
2026-08-31, asserting a choice no ADR had taken, and then "which language it is written in has never
been decided … open on `-02j.3`" until 2026-09-07.* What is still open is this flavor's `block`
form — a refused listener or a 403-analogue through this data plane, described both ways across the
documents and specified neither (`ioc-scaling-enforcement-proxy-x8v`).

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
