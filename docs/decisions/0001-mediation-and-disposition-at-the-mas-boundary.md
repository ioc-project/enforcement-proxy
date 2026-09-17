# 0001 — The proxy mediates L9 conversations and tool calling and applies a `Disposition`

**Status:** Accepted · **Amended in place** 2026-07-29 (previously "L7 Envoy filter/proxy is the
sole allow/block decision point") · **The open fast-path question below was settled** 2026-08-12 by
[0012](0012-the-proxy-only-applies-it-never-decides-locally.md) — the proxy never decides ·
**Delivery scope re-targeted** 2026-08-12 by
[0013](0013-allow-block-first-modify-and-inject-deferred.md) — `allow` and `block` first, `modify` and
`inject` deferred but not dropped; the four-disposition set below remains the target ·
**Naming superseded** 2026-08-13 by
[0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) — the contract is
`ioc.cf.enforcement.v1` and its submit RPC is `GetDisposition` · **Latency framing amended** 2026-08-14
by [0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) — the "CE round-trip" in
*Consequences* below is a **CF** round-trip whose CE fan-out happens CF-side; the constraint it states
is unchanged and stronger

> **Historical implementation-count clarification — 2026-09-17:** References below to six
> contract implementations or sixfold rework describe the original risk, not the current design
> or a count of shipped adapters. ADRs 0021/0030 require one shared Go mediation core. The
> published CF API exists; current field gaps and adapter coverage are documented in
> [the enforcement contract](../specs/enforcement-contract.md) and
> [architecture](../architecture.md).

## Context

The Cognition Fabric exposes three API tiers to Cognition Engines. The **Enforcing Cognition
Fabric APIs** *"allow to block or modify tool calls, L9 messages or inject more messages in an L9
interaction"* and — critically — *"need the enforcement proxy to be in-the-middle of the agent
interaction and have the ability to determine what to do (block/modify)."*

That is a stronger requirement than the one this ADR originally recorded. The earlier decision
scoped the proxy to a binary allow-or-block at an Envoy L7 filter. Three things are wrong with
that framing under the current architecture:

1. **Blocking is not enough.** The fabric asks for `modify` and `inject` as well.
2. **The proxy is not the decider.** It is in-the-middle so that *a Cognition Engine* can decide;
   naming Envoy "the decision point" confuses mechanism with authority.
3. **Envoy is one mechanism among several.** Mediation also has to work through eBPF, Cilium, and
   an in-process interceptor SDK (see [0007](0007-deployment-flavors.md)).

## Decision

The proxy **mediates all in-scope L9 conversations and tool calling** and **applies the
`Disposition`** it receives from the Enforcing Cognition Fabric APIs.

For each mediated item:

1. **Mediate** — be in the path, so the item is available before it takes effect.
2. **Submit** the `L9 messages / tool calls` item through the Enforcing CF APIs.
3. **Receive a `Disposition`**, one of:
   - **allow** — forward unchanged;
   - **block** — the upstream call or message delivery does not happen; the caller receives a
     clear denial;
   - **modify** — the item is amended, and the amended form is what takes effect;
   - **inject** — one or more additional messages are added to the L9 interaction.
4. **Apply** it. The proxy enacts the disposition and does not override it.
5. **Record** one audit record carrying the submitted form, the disposition, the applied form, and
   the correlating trace ID.

**The proxy is mechanism, not policy.** Deciding what is acceptable belongs to the Cognition
Engines. Whether the proxy may additionally apply a *local* fast-path rule to bound latency was
deliberately left open here — and **settled 2026-08-12 by
[0012](0012-the-proxy-only-applies-it-never-decides-locally.md): it may not.** The proxy only applies.
(`ioc-scaling-enforcement-proxy-x3h`, closed.)

The Envoy HTTP filter remains the **default Kubernetes mechanism** for getting in-path, and a
block is still enacted as a synchronous local `403` on the HTTP paths. It is a data-path choice,
not the source of the decision.

## Consequences

- **The Enforcing tier becomes possible.** CASA and the Detective Investigations enforcement layer
  can act on a MAS rather than only report on it. This is the project's reason to exist.
- **The submit/`Disposition` contract is the central artifact.** It is implemented once per data
  path — sidecar+Envoy, eBPF, Cilium, container supervisor, SDK, SLIM mediation endpoint — so
  specifying it late means sixfold rework (*"fourfold" until ADR 0007 gained a fifth flavor, and
  "fivefold" until [0010](0010-slim-mediation-endpoint-flavor.md) added a sixth; both amended
  2026-07-30*). It is
  currently unspecified and is the highest-leverage open item on the roadmap
  (`ioc-scaling-enforcement-proxy-2my`).
- **Amendment introduces a new failure mode.** A faulty `modify` or `inject` silently puts content
  into an agent conversation that no participant said, corrupting the trajectory CF reconstructs
  and any CE finding built on it. The audit record must carry both submitted and applied forms so
  every amendment is reconstructable (`ioc-scaling-enforcement-proxy-9fx`).
- **Latency is a first-order constraint.** Mediation plus a CE round-trip sits on a live
  conversation. The fail-open versus fail-closed default must be chosen explicitly.
- Enforcement remains HTTP/L7-scoped for now. TLS interception, HTTP `CONNECT`, and non-HTTP
  protocols need explicit design; bypass prevention is out of scope
  (see [`../charter.md`](../charter.md)).
