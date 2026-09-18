# 0020 — Fail-closed is the default posture when no `Disposition` arrives

> **Implementation clarification — 2026-09-18:** Local metadata/admission validation failures
> are not CF availability failures. They reject under both postures, record `local_validation`,
> and never forward. Only CF failures enter the configured availability posture.

**Status:** Accepted — 2026-08-28. **Completes
[0012](0012-the-proxy-only-applies-it-never-decides-locally.md)**, which fixed the *shape* of this
answer and left its *value* open. Settles the fail-open-versus-fail-closed item carried on `-2my.1`;
the rest of `-2my.1` still awaits CF.

**Implemented 2026-09-08:** `ENFORCEMENT_FAILURE_POSTURE` accepts `fail_closed` (the default) or
an explicit `fail_open`. On a CF error, `fail_closed` records its posture plus a classified trigger
(`cf_timeout`, `cf_unreachable`, `cf_reference_unresolved`, or `cf_error`) and returns Envoy's local
`403`; `fail_open` records its own posture/trigger and permits the upstream request.

## Context

[0012](0012-the-proxy-only-applies-it-never-decides-locally.md) settled that the proxy never decides
— no local fast-path rule, no local policy evaluation, no inspection of an item that changes what
happens to it. It also settled what happens when no `Disposition` arrives: the proxy applies a
**static, deployment-configured, item-blind posture**, and the record must show the outcome was
applied *without* a disposition rather than attributing it to a Cognition Engine.

That fixed the shape and deliberately left the **value** open. Three conditions trigger it, and they
are not equally likely: the timeout expires, CF is unreachable, or the reference does not resolve
because the content has not reached ingestion (`-2my.4`).

The value could not be argued in isolation until now, because it interacts with a number nobody has:
`-2my.6` asks CF for a measured or committed **end-to-end p95/p99** for `GetDisposition` — the CF-side
aggregate across the Cognition Engines, not any one CE's verdict latency
([0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md)). That figure is still
outstanding, and the timeout derived from it is what determines how often this posture is reached at
all.

What made the decision takeable anyway is that the argument does not turn on the number. It turns on
which failure the project would rather have be **visible**.

## Decision

**Fail-closed is the shipped default.** When the timeout expires, CF is unreachable, or the reference
does not resolve, the proxy **blocks** the mediated item and records the outcome as applied *without*
a disposition, naming the trigger.

**Fail-open remains available and must be set explicitly** in deployment configuration. It is a
supported posture, not a discouraged one — some environments will rightly choose availability — but
it is never what a deployment gets by not choosing.

Two reasons, in order of weight:

1. **A default that degrades silently to zero enforcement makes the enforcement claim untestable.**
   Under fail-open, a proxy that is mediating perfectly and a proxy whose CF connection has been
   broken for a week produce the same observable behaviour on the happy path: traffic flows. The
   difference appears only in an audit record nobody is reading yet. Fail-closed makes the failure
   arrive where it will be noticed, which is the only way an operator learns their enforcement is
   down before an incident does.
2. **The timeout value is not yet known.** With `-2my.6` outstanding, the December build will run on
   a provisional number. Fail-closed makes a bad number *fail the demo*; fail-open makes it silently
   disable enforcement for the slow tail of requests, which is the failure most likely to survive
   into production unexamined.

The `block` this produces is a real `block` and obeys
[`../specs/enforcement-rules.md`](../specs/enforcement-rules.md): the denial is **explicit** on every
transport — an Envoy local `403` on the HTTP paths, the transport-native form on SLIM — because
silent non-delivery is indistinguishable from a network fault.

This is a **proxy-side** decision. Unlike the rest of `-2my.1` it needs no CF agreement, which is why
it can land while the contract's other open items wait.

## Consequences

- **A CF outage halts every mediated conversation, and that is the accepted cost.** This is the
  sharpest edge of `-bpj`: an enforcement layer that visibly disrupts agents gets switched off, and a
  disabled proxy provides zero enforcement. The mitigation is not to soften the default but to make
  the outage short and the posture legible — which is what raises the priority of `-2my.6` rather
  than lowering it.
- **`-2my.6` becomes more load-bearing, not less.** With fail-closed, every millisecond the timeout
  is set too low converts directly into blocked agent traffic. The CF aggregate p95/p99 is now the
  input to an availability characteristic, not only to a latency KPI.
- **It depends on `-2my.4` landing the way we have proposed it.** The proxy's position on the
  ingestion race is that **CF buffers and waits server-side** within the timeout, which absorbs
  ingestion lag CF-side and keeps it out of this posture entirely. If CF instead returns a
  *not-yet-resolvable* response, then under fail-closed every ingestion lag becomes a blocked
  message — an availability characteristic driven by trace-pipeline timing rather than by any
  cognition decision. That outcome would warrant revisiting this default, and the contingency is
  recorded here rather than discovered later.
- **The audit record must carry the posture and the trigger.** 0012 requires the record to show the
  outcome was applied without a disposition; that is not sufficient to debug a fail-closed
  deployment. `AuditRecord` v1 (`-06w.1`) must name **which posture was configured** and **which of
  the three triggers fired**, so a spike in blocks can be attributed to a timeout, an unreachable
  CF, or an unresolved reference without correlating against another system.
- **Two spec open items close.**
  [`../specs/enforcement-rules.md`](../specs/enforcement-rules.md)'s *"the fail-open versus
  fail-closed posture … not its default value"* and
  [`../specs/enforcement-contract.md`](../specs/enforcement-contract.md)'s corresponding *Still open
  after 0011* bullet are both answered.
- **It is consistent with the posture the project has taken elsewhere.** 0012 refused the proxy a
  local decision; [0017](0017-the-container-supervisor-mediates-transparently-only.md) refused to
  ship a silently bypassable interception mode;
  [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) refused to claim coverage
  that is not mediated. In each case the project chose a visible limitation over an invisible gap.
  This is the same choice applied to the failure path.
