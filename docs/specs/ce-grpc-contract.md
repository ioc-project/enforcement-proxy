# Spec — The Enforcement contract: Cognition Fabric API tiers and `ioc.ce.v1`

Pointer-spec for how the proxy reaches a Cognition Engine. The byte-level contract is committed with
the proto sources when the API lands.

This is the **Enforcement** contract — one of the proxy's two contracts against CF. The other is the
emit-only **Tracing** contract, [`tracing-contract.md`](tracing-contract.md).

## The three tiers

The fabric exposes three API tiers to Cognition Engines. They form a **capability ladder**, and only
one of them involves this proxy. This table is the canonical form of the ladder — the architecture
page keeps only a summary of it ([`../architecture.md`](../architecture.md)):

| Tier | Reads MAS data | Talks to the MAS | Changes what the MAS does | Needs the proxy in-path | Named consumers |
|---|---|---|---|---|---|
| **Analytics CF APIs** | yes | **no** | no | no | Security Detections, CASA |
| **Active CF APIs** | yes | yes — messages; tool calling is **read-only** | no | no | fact-checking CE, Interrogation for Detective Agent CE |
| **Enforcing CF APIs** | yes | yes | **yes — block / modify / inject** | **yes** | Detective Investigations enforcement layer, CASA |

The Enforcing tier *"need[s] the enforcement proxy to be in-the-middle of the agent interaction and
have the ability to determine what to do (block/modify)."* **That tier is this project's surface.**
The Analytics and Active tiers do not require an in-path component and are not ours to build — though
the traces the proxy emits over the [Tracing contract](tracing-contract.md) feed what Analytics
exposes.

## The Enforcing-tier exchange

```
proxy  ──  L9 messages / tool calls  ──▶  Enforcing CF APIs  ──▶  Cognition Engine
proxy  ◀──────────  Disposition  ──────────┘
```

The proxy submits the mediated item and applies the returned `Disposition` — `allow`, `block`,
`modify`, or `inject`. See [`enforcement-rules.md`](enforcement-rules.md) for the apply semantics
and [decision 0001](../decisions/0001-mediation-and-disposition-at-the-mas-boundary.md) for why the
proxy applies rather than decides.

## What a CE is

A **standalone gRPC service**, not code running inside the proxy. See
[decision 0004](../decisions/0004-cognition-engine-is-an-out-of-process-grpc-service.md) for why
(isolation, polyglot, independent release).

## `ioc.ce.v1` at a glance

The wire form beneath the Enforcing tier:

- Versioned proto package **`ioc.ce.v1`**, committed so every CE can generate or vendor the same
  contract.
- Core calls:
  - **`Evaluate`** — returns the decision that becomes the `Disposition`.
  - **`GetInfo`** — capability and metadata, including which disposition kinds a CE can produce.
- Deliberately **transport-clean**: request and decision messages carry no Envoy types. They are a
  semantic mirror of the proxy's domain types, which is what lets the same contract serve all six
  deployment flavors ([decision 0007](../decisions/0007-deployment-flavors.md)). Since
  [decision 0010](../decisions/0010-slim-mediation-endpoint-flavor.md) added a flavor that is not on
  HTTP at all, this is now a hard requirement rather than a stylistic one.
- Chain orchestration, admin, and filter handling remain proxy-side; the CE only answers the
  contract.

## Not yet specified — the roadmap's highest-leverage gap

The submitted-item and `Disposition` **message shapes are open**:

- Does `modify` return a replacement item or a patch?
- How is an injected message attributed, so it is distinguishable from something an agent said?
- Is the call synchronous on the request path, and what is the latency budget?
- What is the **fail-open versus fail-closed default** when a CE is unreachable?
- May the proxy apply a local fast-path rule alongside CE dispositions
  (`ioc-scaling-enforcement-proxy-x3h`)?
- **What does the submitted item actually carry — content, or a reference to content?** Payload
  (message body, tool name and arguments) versus identifiers only (`agent_id`, `mas_id`, `trace_id` /
  `span_id`, session identity, the L9 `message.episode` URN), with CF resolving content from what it
  has already ingested. A reference-only submit is what an event-driven fabric invites — OXP
  publishes observability events, CF subscribes, applies policy, and calls the CE — but it makes the
  synchronous decision depend on content already being ingested and indexed, while the proxy holds
  the conversation open. A payload-carrying submit removes that race and puts full conversational
  content on this contract instead. Tracked as `ioc-scaling-enforcement-proxy-2my.2`, which gates
  `-2my.1`.
- **How is the transport identified?** The submitted item now arrives from HTTP *or* from SLIM, so
  it needs a **transport discriminator** and room for SLIM addressing — the source and destination
  name triples, the session identity, the channel name for group traffic, and the L9 `message.episode`
  URN. A CE that reasons about an L9 episode needs the last of these; a CE that reasons about reach
  needs the first. See [`slim-mediation.md`](slim-mediation.md).

**One requirement is already settled and must be honored here:** the submitted-item message
**carries trajectory context, attached CF-side** — the proxy submits what it mediated and never
fetches context itself. The message shape has to make room for it, and the Enforcing tier owns
populating it before a CE is invoked. Decided 2026-07-30 against `specs/architecture.pptx`; closes
`ioc-scaling-enforcement-proxy-m5z`, and is a hard input to
`ioc-scaling-enforcement-proxy-2my.1`.

This contract is implemented **six times** — sidecar+Envoy, eBPF, Cilium, the container supervisor,
the interceptor SDK, and the SLIM mediation endpoint — so specifying it late means sixfold rework.
Tracked as `ioc-scaling-enforcement-proxy-2my`.

## Where it lives

The proto and generated adapter live with the backend API surface — see
[`../../backend/api/README.md`](../../backend/api/README.md) and the public author API in
[`../../backend/pkg/README.md`](../../backend/pkg/README.md). Client stubs are generated into
[`../../sdk/README.md`](../../sdk/README.md).
