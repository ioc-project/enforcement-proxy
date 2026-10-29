# 0024 — Tracing leaves December, and the audit record is the December evidence surface

**Status:** Accepted — 2026-08-31. **Re-targets the December delivery scope** set by
[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) and re-ordered by
[0023](0023-the-agentbridge-is-the-default-flavor.md) — the three flavors and the 2026-12-15 date are
unchanged; what leaves is the **whole tracing workstream, the contract spec included**. **Completes
the direction [0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) started**, which removed
the eBPF half of it on 2026-08-28. **Makes the operating-model distinction in
[0008](0008-white-box-and-black-box-operating-models.md) unobservable in the December prototype.**
Does **not** change [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)'s destination
claim or [0003](0003-traceparent-propagation-in-scope.md)'s propagation obligations — both remain
architecture of record; only their date moves. Retires the *Trace completeness in CF* KPI into the
charter's *Retired targets*.

> **Resolved — 2026-10-29:** 0033 was never accepted and is now recorded as superseded by
> [0036](0036-cfn-enforcement-contract-v1.md); the historical note follows.
>
> **Open reconciliation — 2026-09-17:** [0033](0033-content-availability-and-item-identity-before-enforcement.md)
> proposes how CF obtains the exact item before deciding. It is not accepted and does not supersede
> this decision. Post-apply emission cannot satisfy a decision waiting for the same item.
> Current code preserves trace identity but emits no content to CF ingestion. Envoy's traceparent
> composition in ADR 0030 is distinct from the deferred full tracing pipeline.

> **Delivery-scope amendment — 2026-09-17:** Accepted [ADR 0035](0035-proposed-delivery-sequencing.md)
> reduces December delivery to AgentBridge relay and Kubernetes/Envoy via explicit manifests.
> Supervisor and automatic injection are deferred without replacement dates. December 15 stays
> unchanged. Earlier three-flavor/dated-supervisor statements below are historical; remaining
> architecture and behavior decisions are retained.

## Context

Tracing has been in the December prototype since the 2026-07-30 rebaseline, and it is not a small
part of it. Five dated commitments carry it: the `-3dz` epic (2026-11-20) with the Tracing contract
spec `-3dz.2` (2026-10-02) and the white-box OTel path `-3dz.1` (M5, 2026-11-20); the `-15c`
`traceparent` epic (2026-10-16); and black-box propagation into CF ingestion `-9xf.1` (M3,
2026-10-16). Above them sit a charter KPI — *Trace completeness in CF*, ≥95% black-box and 100%
white-box — a dependency row (`P2`, CF, Oct 2026), and an M8 acceptance criterion requiring an
end-to-end correlation trail into CF ingestion.

Three pressures on that commitment are already recorded in this repository, and they point the same
way.

**December is carrying two unwritten CF contracts, and only one of them is load-bearing.** Both
require agreement with a peer T3 that does not report to us.
[`../dependencies.md`](../dependencies.md) records `P3` — the Enforcement contract — as *"the
critical path"*, and the charter calls the pair *"the largest open item in this charter."* `-2my.1`,
the Enforcement spec, carries twelve dependency edges and nine of its blockers are undated against a
2026-09-11 date; the bead audit of 2026-08-31 found M2 unschedulable as modelled. `P2`, the Tracing
contract, is still *"Not started — contract not yet written."* Specifying two contracts with the same
counterparty inside one milestone, when the first is already late by its own dependency graph, is the
kind of commitment that fails quietly at both ends.

**[0023](0023-the-agentbridge-is-the-default-flavor.md) has just concentrated December's risk.**
Making the AgentBridge the lead deliverable put the project's only external dependency — AGNTCY,
`P9`, `-8gt`, no engagement opened — onto the first thing December has to produce. Adding
schedule pressure elsewhere in the same milestone is the opposite of what that decision needs.

**Tracing is not the reason this project exists.** [`../architecture.md`](../architecture.md) is
explicit that only the **Enforcing** tier requires an in-path component, and that Analytics is a
fabric surface we feed but neither serve nor build. A December prototype that mediates an L9
interaction, submits it, and applies a `block` proves the project's central claim — that CASA and
Detective Investigations cannot act on a MAS until this proxy is in path. A December prototype that
emits beautiful traces but mediates nothing proves none of it. When something has to give, this is
the half that can.

What has *not* changed is the architecture. [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)
settled that traces reach CF ingestion over `ioc.cf.tracing.v1` and not OXP, and nothing here
reopens that. This ADR moves a date.

## Decision

**The whole tracing workstream leaves the December 2026 prototype, including the contract spec.**
`-3dz` and `-15c` lose their due dates and move to *Planned (Unscheduled)*; `-3dz.1` (M5), `-3dz.2`
and `-9xf.1` (M3) lose theirs with them. **December carries exactly one CF contract: Enforcement
(`ioc.cf.enforcement.v1`).**

**The audit record is the December evidence surface, and it is now the only one.** `-06w` —
one record per mediated item carrying the submitted form, the disposition, the applied form and the
reason — is what makes a December `block` falsifiable, rendered through the explorer UI. M8 stops
claiming an end-to-end correlation trail into CF ingestion.

**Three things explicitly stay, so that nobody strips them on the strength of this ADR:**

| Stays | Why |
|---|---|
| **The Tracing contract as architecture of record** | Still two outbound contracts, both to CF, nothing inbound but the `Disposition` and the `IngestAck` ([0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)). Undated is not retired. |
| **`trace_id` in the Enforcement request** | It is a field of `ioc.cf.enforcement.v1`, not of the Tracing contract ([0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)), and [`../specs/enforcement-contract.md`](../specs/enforcement-contract.md) calls it *"the join key"*. The audit record carries it. **What leaves is emission, not correlation identity.** |
| **`traceparent` propagation obligations** | [0003](0003-traceparent-propagation-in-scope.md) keeps its claims — preserve, create, forward, log — as architecture. They simply have no December date. |

**The *Trace completeness in CF* KPI retires** into the charter's *Retired targets* table, on the
terms [0013](0013-allow-block-first-modify-and-inject-deferred.md) set: it returns when tracing is
scheduled.

This is **deferred, not dropped**, and the distinction matters as much here as it did for `modify`
and `inject`. Every flavor still has a trace-propagation mechanism in the architecture of record.
None of them has a date.

## Consequences

- **The white-box / black-box distinction becomes unobservable in December, and the demo must not
  imply otherwise.** [0008](0008-white-box-and-black-box-operating-models.md) distinguishes the two
  models by exactly one thing: who produces the trace. With no tracing, the December prototype has no
  way to show a difference between them. **Black-box *mediation* still ships and is still the adoption
  argument** — enforcement from a deployment change alone, with the workload unmodified — and that is
  the claim the charter actually rests adoption on. **Black-box *tracing* cannot be demonstrated at
  all.** A demo that shows mediation on an uninstrumented MAS and lets the audience infer the
  observability story is the failure this bullet exists to prevent.
- **`-06w` becomes load-bearing and singular.** It was one evidence surface among several; it is now
  the only thing standing between a demonstrated `block` and an unfalsifiable claim. `-06w.1`
  (AuditRecord v1) rises onto the critical path. Its **`TraceItem` parity requirement becomes
  forward-looking design rather than December work** — the schema must still be shaped so parity is
  non-breaking when tracing is scheduled, which is cheaper to do now than to retrofit.
- **Two of the eight milestones lose their dates: M3 and M5.** M3 spanned two beads, and only the
  tracing one moves: `-9xf.1` (black-box propagation into CF ingestion) goes undated, while
  `-9xf.2` (operator discovery and sidecar injection) is **mediation** and keeps 2026-10-16. Whoever
  owns the milestone labels should decide whether M3 survives as a label at all.
- **`P2` goes undated, and that cuts both ways.** It reduces what CF is waiting on from us, which is
  genuinely good news for a peer T3 we are already late to. It also means **CF cannot build ingestion
  against a contract we have not written**, and CF planned against an October date. That is a
  conversation to have with the CF T3, not a silence to keep — and it is the second thing in two days
  (with `-8gt`) that this project owes a counterparty.
- **`-2my.3` gets more important, not less.** With nothing emitted, the audit record's item-level
  identity is the only way to distinguish two mediations within one conversation — and that bead
  already records that `trace_id` alone is insufficient. Removing tracing removes the *other* place
  that ambiguity could have been resolved.
- **The explorer UI's December content narrows.** `-3sm.2` is titled *"Observability console —
  dispositions and traces"* and is dated 2026-12-15. The traces half now has no December source.
  Either its scope is re-cut to dispositions and audit records, or its title stops promising traces.
- **`-4hf` keeps its question and loses its urgency.** Where the OTel-to-`TraceItem` mapping lives —
  custom exporter, collector-side adapter, or SDK-native emission — is still open and still needs an
  answer before white-box tracing ships. It no longer needs one by December.
- **This is the third reduction in the same direction, and the record should be read as one
  sequence.** [0013](0013-allow-block-first-modify-and-inject-deferred.md) removed `modify` and
  `inject`; [0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) removed the eBPF trace
  path; this removes tracing entirely. Against that, [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)
  added a flavor and [0023](0023-the-agentbridge-is-the-default-flavor.md) re-ordered the set onto its
  riskiest member. **December is now narrow and deep rather than broad**: one contract, three flavors,
  `allow` and `block`, evidence from the audit record. Whoever owns the KPI targets (`-j5d`) should
  read all five decisions together before confirming any number.
