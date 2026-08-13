# 0013 — `allow` and `block` first; `modify` and `inject` are deferred, not dropped

**Status:** Accepted — 2026-08-12. Re-targets scope set in
[0001](0001-mediation-and-disposition-at-the-mas-boundary.md) and the [charter](../charter.md). · **Naming superseded** 2026-08-13 by [0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) — the Enforcement contract is now `ioc.cf.enforcement.v1`; `ioc.ce.v1` is kept below as the historical record

## Context

[Decision 0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) recorded the
response surface agreed with CF: `action: allow | block`, with `modify` marked TBD and `inject` not
enumerated at all. Neither content-bearing disposition is applicable as agreed — `modify` carries no
replacement and no patch, and `inject` has no representation on the wire (`-2my.5`).

That left a choice: hold the contract open until the response surface is extended, or aim the first
implementation at what is already agreed. The project has an unbuilt data path, six flavors to
implement it in, and a December prototype; the contract is the gate on all of it.

## Decision

**`allow` and `block` are the enforcement target for the initial milestones.** `modify` and `inject`
are **deferred and reviewed once those milestones are reached** — explicitly *deferred, not dropped*.
They remain the target architecture; they are not the target of the first delivery.

The deferral covers **both** content-bearing dispositions. They share one blocker — a `Disposition`
that can carry content — so they are reviewed together rather than separately.

## Consequences

- **The contract must reserve room for them now.** Adding `modify` and `inject` later must not be a
  breaking change to `ioc.ce.v1`: the action enum needs reserved values and the response needs a
  reserved slot for amended or injected content. This is cheap to do while the proto is unwritten and
  expensive afterwards, across six implementations. `-2my.5` is re-scoped to exactly this, and still
  blocks `-2my.1`.
- **"Apply, do not reinterpret" survives, and matters more.** CF's agreed response still lists
  `modify` as TBD, so a proxy may one day receive a disposition it was not built to apply. It must
  **fail explicitly** rather than downgrade to `block` or silently narrow the outcome — the rule in
  [`../specs/enforcement-rules.md`](../specs/enforcement-rules.md) that stops a component from
  claiming enforcement it cannot deliver.
- **Do not re-open [0010](0010-slim-mediation-endpoint-flavor.md) on the strength of this.** That ADR
  terminates MLS on SLIM, and its argument was that a payload-blind position cannot `modify` or
  `inject`. An allow/block-only interim is satisfiable at metadata level, so the interim alone would
  not justify terminating MLS — but the *target* keeps both dispositions, and the **Tracing** contract
  needs payload regardless, which is where 0011 already moved that justification. The trade stands.
  Reversing it would be re-deciding the target architecture, not following from this ADR.
- **Blast radius shrinks in the interim.** The charter notes the proxy carries "a wider blast radius
  than a pure allow/block component" because it may *change* live conversations. Until the deferral
  is lifted, it is a pure allow/block component — a smaller early risk, and one fewer novel failure
  mode while the data path is being proven.
- **The `modify`/`inject` correctness risk is deferred with them.** `-9fx` — a faulty amendment
  silently puts content into a conversation that no participant said — is unchanged and unresolved,
  but it is no longer an M4 exposure.
- **Milestones re-scope.** M4 (`-qmp.2`) becomes apply `allow` and `block` on a live L9 interaction;
  the M8 demo (`-58t.7`) exercises the same. Follow-up work carries `modify` and `inject`.
- **The charter is re-targeted, and the record is kept.** The Dec 2026 KPIs and success criteria named
  `modify` and `inject` explicitly. Those targets move; the superseded wording is retired in place in
  [`../charter.md`](../charter.md) rather than deleted, so the reduction in commitment is visible
  rather than quietly edited away. This is a real reduction in what the T3 promises by December and
  should be read by whoever owns those targets (`-j5d`).
