# 0008 — White-box and black-box operating models are both supported

**Status:** Accepted · **Amended** 2026-07-29 by
[0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md) — both models emit to **CF
ingestion**, not OXP · **Black-box mechanism amended** 2026-08-28 by
[0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) — wherever this ADR says black-box
propagation is carried by *"eBPF or Envoy filters"*, read **the Envoy filter plus the Wasm injector**:
the proxy ships no privileged eBPF loader, and eBPF signal is consumed rather than loaded. Its
consequence *"two ingest paths to build"* is likewise one path plus an OTel mapping, and the
**separate 100% / ≥95% per-model KPI targets it cites were retired** by
[0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) (see the charter's *Retired
targets*)

**Made unobservable in December** 2026-08-31 by
[0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) — this ADR distinguishes the
two models by exactly one thing, **who produces the trace**, and tracing has left the December 2026
prototype. So the December prototype cannot demonstrate a difference between them. The models
themselves are unchanged and remain architecture of record. **Black-box *mediation* still ships and is
still the adoption argument**; black-box *tracing* does not, and the demo must say so rather than let
an audience infer it.

## Context

Enforcement quality depends on the context available when a `Disposition` is requested, and that
context comes from reconstructed trajectories. So the question of *who instruments the MAS*
determines both how good enforcement can be and how hard it is to adopt.

Two situations occur, and they pull in opposite directions:

- The team **owns** the MAS. It can instrument its agents, and in-process instrumentation sees
  tool names, arguments, and intent — semantically far richer than anything visible at a network
  boundary.
- The team **does not own** the MAS. This is IoC's stated target: *"distributed and gray-box
  scenarios where cognitive communication and control are not properties that a developer can
  design for from scratch."* Agents come from other teams, other vendors, other organizations, and
  there is no realistic path to instrumenting them.

Supporting only the first case would produce a component that demos well and cannot be deployed
where it matters. Supporting only the second would discard the richest available context for
first-party agents.

## Decision

Support both, as named operating models, and make the distinction explicit in every deliverable:

| | **White-box** | **Black-box** |
|---|---|---|
| MAS application is | owned and instrumented | neither owned nor instrumented |
| Trace path to CF ingestion | the application emits directly, via an **OpenTelemetry-based SDK** | **the proxy propagates traces**, through **eBPF or Envoy filters** |
| Semantic richness | high — tool names, arguments, intent visible in-process | boundary-level, enriched by CF trajectory reconstruction |
| Integration effort | a code change in every agent | a deployment change; no application change |
| Fits | first-party agents, product teams, development and test | gray-box and cross-vendor MAS — IoC's target |

- **White-box** instrumentation is **OpenTelemetry-based**. We do not invent a telemetry protocol at
  the application boundary; an OTel-based SDK is what MAS applications adopt. Since
  [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md) made ingestion a CF-native
  contract, those spans have to be mapped onto `ioc.cf.tracing.v1` somewhere —
  `ioc-scaling-enforcement-proxy-4hf`.
- **Black-box** trace propagation is **the proxy's own responsibility**, carried by eBPF or Envoy
  filters ([0002](0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md)). Instrumentation is
  never a precondition on the workload.
- **Both models terminate at the same contract** — CF ingestion over `ioc.cf.tracing.v1`
  ([0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)). The models differ in who
  produces the trace, not in where it goes.
- The mediation and `Disposition` semantics are **identical** in both models
  ([0001](0001-mediation-and-disposition-at-the-mas-boundary.md)). The models differ in how
  observability arrives, not in how enforcement works.

**Black-box is the adoption argument, and it is why it is not the fallback.** It reduces integration
to a deployment change, so an organization can enforce on a MAS it did not write. Treating it as a
degraded mode would invert the priority: it is the case IoC actually targets.

## Consequences

- **Trace completeness is reported per model, not in aggregate.** The charter carries separate KPI
  targets — 100% white-box, ≥95% black-box — because a single blended number would hide a failing
  black-box path behind well-instrumented first-party agents.
- **Two ingest paths to build and keep working**: an OTel-based SDK integration, and eBPF/Envoy
  propagation. Both land under the CF trace-ingestion and trace-correlation epics.
- **Disposition context differs by model**, so a CE may see thinner input in black-box mode. How
  much CF trajectory reconstruction closes that gap is an open question
  (`ioc-scaling-enforcement-proxy-7zk`).
- **The white-box OTel SDK and the interceptor SDK are different things** and must not be conflated:
  the OTel SDK is instrumentation for observability, while the interceptor SDK is a **mediation
  data path** that replaces the sidecar ([0007](0007-deployment-flavors.md)). A workload may use
  either, both, or neither.
- The black-box guarantee is bounded by non-bypassability: traffic that never reaches the proxy is
  unenforced, and the audit record must not imply otherwise
  (`ioc-scaling-enforcement-proxy-4fo`).
