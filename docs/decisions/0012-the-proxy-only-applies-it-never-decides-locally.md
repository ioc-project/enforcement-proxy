# 0012 — The proxy only applies; it never decides locally

**Status:** Accepted — 2026-08-12. Resolves the disagreement
`ioc-scaling-enforcement-proxy-x3h`, open since 2026-07-29. · **Latency framing amended** 2026-08-14 by
[0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) — the "CE round trip" in
*Context* below is a **CF** round trip whose CE fan-out happens CF-side; since the proxy has no local
fast path, that budget is entirely outside its control, which makes the decision below more binding
rather than less. · **Completed** 2026-08-28 by
[0020](0020-fail-closed-is-the-default-posture.md) — this ADR fixed the *shape* of the no-disposition
posture (static, deployment-configured, item-blind, recorded as applied *without* a disposition) and
left its *value* open; 0020 sets that value to **fail-closed by default**, with fail-open available
only when configured explicitly.

**Implemented 2026-09-08:** the Envoy Go adapter no longer issues a local `413` merely because its
in-memory body prefix reaches `MAX_MEDIATED_BODY_BYTES`. It applies Envoy backpressure, retains a
marked-truncated metadata-only audit capture with the observed byte count, then still asks CF for
the `Disposition` and records the result. The limit is therefore a capacity bound on local
retention, not a second decision path.

## Context

`x3h` asked whether the proxy may apply a **local fast-path rule** alongside CE dispositions, or
whether every outcome must come from a `Disposition` returned by the Enforcing CF API. It was raised
as a latency mitigation: mediation plus a CE round trip is synchronous on the critical path, and an
enforcement layer that visibly slows agents down gets switched off — a disabled proxy enforces
nothing (`ioc-scaling-enforcement-proxy-bpj`). Against that, a local rule creates a second decision
path that is harder to audit and can drift from CE policy.

[Decision 0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) sharpened the
question. A reference-only, blocking submit produces **three** ways the proxy can find itself with no
`Disposition` in hand: the CASA-derived timeout expires (`-2my.6`), CF is unreachable, or CF cannot
resolve the reference because the content is not ingested yet (`-2my.4`).

## Decision

**The proxy only applies. It never decides.**

No local fast-path rule, no local policy evaluation, and no local inspection of a mediated item that
changes what happens to it. Every enforcement outcome traces to a `Disposition` returned by the
Enforcing CF API.

This makes explicit what [0001](0001-mediation-and-disposition-at-the-mas-boundary.md) and the
charter already asserted — *the proxy is mechanism, not policy* — and closes the one place the
project had left it negotiable.

## Consequences

- **Latency has no local escape hatch.** The fast path was the mitigation on the table for `-bpj`,
  and it is now off the table. The remaining levers are all elsewhere: the timeout derived from the
  slowest in-scope CE (`-2my.6`), the buffering cost on the mediation side, and transport — a SLIM
  message is already a discrete unit, so it carries no streaming penalty
  ([0010](0010-slim-mediation-endpoint-flavor.md)). If the p95 budget cannot be met by those, the
  answer is a conversation with CF about the CE budget, **not** a local rule.
- **This does not settle fail-open versus fail-closed, and that is now the sharp edge.** When no
  `Disposition` arrives, the proxy still does *something*. Two constraints follow from this ADR:
  1. **The default must be a static, deployment-configured posture** — fail-open or fail-closed as a
     setting — and **must not inspect the item**. A default that reads the item and picks an outcome
     from what it sees is a local decision reintroduced through the back door, whatever it is called.
  2. **A degraded outcome must be recorded as such.** The audit record has to distinguish *"applied
     because a CE said so"* from *"applied because nothing came back in time"*, or the request log
     silently attributes proxy behaviour to the fabric. See
     [`../specs/request-log.md`](../specs/request-log.md) and `-06w`.

  The posture itself remains open under `-2my.1`.
- **Auditability is the payoff.** One decision path means the record answers "why did this happen?"
  with either a CE identity and a disposition, or an explicit degradation event. There is no third
  category to reconcile.
- **Drift risk is gone.** No local rule can diverge from CE policy, because there is no local rule.
- **The proxy stays portable across the six flavors.** A fast path would have had to be implemented
  and kept consistent six times over (`-8pu`), including in the SLIM endpoint, where the proxy is a
  session participant rather than an HTTP filter.
