# Roadmap

<!-- kind: generated · source of truth: Beads epics (.beads/issues.jsonl) -->

This roadmap is a static snapshot generated from Beads **epic** rows only. Ignore ordinary issues,
tasks, risks, and discussion rows when generating this page; they belong in `issues.md`,
`discussions.md`, `status.md`, or `actions.md`.

**Language update — 2026-09-10:** ADR 0030 supersedes the native-Rust placement in older entries.
The mediation core and named adapters use Go; `-02j.3` remains closed.

## Intent

Deliver a working **Enforcement Proxy prototype and demo in mid-December 2026**. The demo proves the
project's central claim: CASA and Detective Investigations cannot enforce on a MAS until this proxy
is in path.

The proxy mediates L9 conversations and tool calls, submits each item to the Enforcing Cognition
Fabric APIs, receives a `Disposition` (`allow` and `block` in the initial delivery; `modify` and
`inject` deferred to a later review, [ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)), applies it, records
what happened, and emits the correlated trace into CF ingestion. Two contracts, both against CF:
**Enforcement** (`ioc.cf.enforcement.v1`) and **Tracing** (`ioc.cf.tracing.v1`).

**December carries one of those two contracts, not both.** Re-targeted 2026-08-31 by
[ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md): the whole
tracing workstream — `3dz` and `15c`, **the contract spec included** — leaves the December prototype
and moves to *Planned (Unscheduled)*. December is **Enforcement only**, and its evidence is the
**audit record** (`06w`), which is now the prototype's only evidence surface. `ioc.cf.tracing.v1`
remains architecture of record with no date; `trace_id` survives in the Enforcement request as the
join key, so what left is *emission*, not correlation identity. This completes the direction
[ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) started and **retires the
*Trace completeness in CF* KPI**. One consequence to state rather than discover: with no tracing the
**white-box/black-box distinction has nothing to show in December** — the two differ only in who
produces the trace — so black-box *mediation* is December's adoption argument and black-box *tracing*
is not demonstrated.

**Six flavors exist; December carries three, and the AgentBridge leads them.** Re-targeted
2026-08-14 by [ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)
and re-ordered 2026-08-31 by
[ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md): the December prototype carries
the **AgentBridge** (`02j`) — **the default flavor** and the lead deliverable — the **Kubernetes
flavor** (sidecar + Envoy filter, brought under mediation by the control plane — `qmp`, `9xf`), and
the **container supervisor flavor** (`df5`). Only the **Cilium flavor** (`edg`) remains in
**January 2027**; the **interceptor SDK** (`ifh`) is planned but unscheduled — see *Planned
(Unscheduled)*.

**Kubernetes remains the primary production substrate**, served by the sidecar + Envoy flavor — a
separate claim from defaulthood, which ADR 0023 keeps. *Superseded ordering, kept per* retire, don't
delete: "the **Kubernetes flavor** … the **container supervisor flavor** (`df5`), and the **SLIM
mediation endpoint** (`02j`), pulled in from January." *The flavor set, the bars and the 2026-12-15
date are unchanged — only the order is. Read it deliberately, though: leading with the AgentBridge
puts the project's only external dependency (AGNTCY, `P9`, `8gt`, no engagement opened) on the
**lead** deliverable rather than the third of three.*

**One core, three adapters** — three *named*; five slots for six flavors, because Cilium's and the
SDK's are deferred and eBPF has none
([`architecture.md`](architecture.md#six-flavors-five-adapter-slots--and-the-arithmetic-is-deliberate)).
Since
[ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md) the **mediation
adapter is the only per-flavor component**, which is what bounds `8pu` — and building the AgentBridge
first is what makes the shared core's transport-neutrality structural rather than aspirational. The
AgentBridge may optionally run beside a **containment layer**
([ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md), `02j.7`,
2027-01-29), which **contains but does not mediate** and so adds nothing to the coverage claim.

**The eBPF black-box trace path is no longer a December deliverable.** Amended 2026-08-28 by
[ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md): the proxy ships no
privileged eBPF loader, propagation has no passive form, and so `15c.1` loses its date rather than
being rescoped into a deliverable contingent on cluster tooling the project neither ships nor
requires. December's black-box correlation is carried by the **Envoy filter and Wasm injector**
alone, which `architecture.md` already held sufficient on the sidecar flavor. `9xf.1` (M3) survives
and still integrates black-box propagation into CF ingestion — without the eBPF component its title
still names. The three-flavor claim above is untouched. *Overtaken 2026-08-31 by
[ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md): `9xf.1` has
now lost its date too, along with the rest of tracing. 0018 was the first half of one reduction rather
than a standalone trim — `9xf.2` (operator discovery and sidecar injection) is mediation and keeps
2026-10-16.*

What keeps the mid-December date credible is no longer the flavor count but the **narrowed bar per
flavor**: the supervisor ships **transparent interception only** — the delegated mode does not ship
at all ([ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md)) — and
the AgentBridge ships point-to-point and SLIMRPC only, with group channels deferred (`02j.2`) and
agent-to-LLM HTTPS explicitly outside its coverage boundary
([ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) — the optional
containment layer constrains that leg without covering it). The trade is deliberate — leading with
SLIM proves the enforcement loop on the transport L9 names as its exemplar, at the cost of putting an
**external dependency (AGNTCY, `P9`) on the December critical path** with no engagement yet opened
(`8gt`) — and since ADR 0023 that dependency gates the **lead** deliverable, which concentrates the
December risk rather than adding to the December scope.

*Retired 2026-07-30 wording, kept per* retire, don't delete: "**Six flavors exist; December carries
two** … The **SLIM mediation endpoint** (`02j`) and the **Cilium flavor** (`edg`) follow in **January
2027** … two flavors prove the mediation abstraction, and the remaining ones reuse it rather than race
it."

## Generation Rules

Read `.beads/issues.jsonl` and select only rows with `issue_type: epic`.

- Include open epics in the active roadmap.
- Include closed epics only in **Completed / Retired Epics**.
- **An open epic with no due date is unscheduled** — list it under **Planned (Unscheduled)**, not in
  **Active Epics**. Since the 2026-07-30 rebaseline that is `ifh` and its children, which also carry
  `priority: 3` so they do not outrank dated work in `bd ready`.
- Ignore child tasks and issue-log rows completely.
- Use Beads for title, priority, status, due date, labels, and close reason.
- Use each epic description for the role and done condition.
- **Prefer the Beads `assignee` when one is set.** Since the 2026-08-14 ownership rebalance every
  epic in **Active Epics** carries one, so the fallback should no longer fire — see
  [`team-assignments.md`](team-assignments.md) for the authoritative split: Jean holds global
  architecture, the **AgentBridge** (the default flavor) and **sidecar + Envoy** flavors and the black-box trace path (no longer
eBPF-based — [ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md)), Corentin the
  **container supervisor** and **Cilium** flavors plus deployment tooling and L9, Rafael the
  contracts, the UIs and tracing/observability. Usernames in `bd` are
  `jdiaconu`, `copasseron`, `rafaelsi` (`ioc-scaling-enforcement-proxy-1jo`).
- The integrated delivery target is **2026-12-15**, with earlier epic dates preserving integration
  and demo-hardening buffer. Epics dated **2027-01-29** are the January follow-on and are
  deliberately outside the December prototype — since 2026-08-14 that is the Cilium flavor (`edg`),
  not the SLIM epic. (SLIM's deferred group-channel work, `02j.2`, is also January, but it is a child
  task and so does not appear in **Active Epics** under the rule above.)

## Delivery Shape

| Window | Epic focus | Delivery intent |
|---|---|---|
| Sep 2026 | Cognition Engine integration | Specify the Enforcing CF API contract (`ioc.cf.enforcement.v1`). This is the highest-leverage dependency because every data path implements it. |
| Oct 2026 | Control plane / operator; Request logging & audit | Make mediated traffic deployable and reconstructable. **Trace correlation and the CF Tracing contract left this window on 2026-08-31** ([ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)) — `15c` and `3dz` are unscheduled, so what lands here is the operator (`9xf.2`) and the audit record (`06w`, `06w.1`), which is now the only evidence surface. *Superseded wording: "Trace correlation; CF Tracing contract … The Tracing contract lands here because black-box propagation has no emit target until it does."* |
| Nov 2026 | Enforcement proxy core; Container supervisor flavor; SLIMRPC relay (`02j.1`) | Prove the core mediate-submit-apply loop on the **three December flavors** — the **AgentBridge** (the default flavor and lead deliverable, [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md)), Kubernetes (sidecar + Envoy), and the container supervisor — **CF trace ingestion left this window on 2026-08-31** ([ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)); `3dz` is unscheduled. The shared mediation abstraction (`8pu`) is drawn here and must now be **transport-neutral by SLIM, not by Cilium**: it has to cross the HTTP/non-HTTP boundary inside December rather than after it. |
| Early Dec 2026 | Integration and demo hardening | Stabilize the end-to-end prototype pieces against the epic acceptance conditions. |
| **2026-12-15** | Integrated prototype + demo | Run the demo with at least one CE exercising **block** — **primary scenario: a SLIM MAS mediated by the AgentBridge** since [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md), with the Kubernetes MAS as the second scenario. **Three flavors in scope, not six**, each to a narrowed bar. *(Re-targeted 2026-08-12 by [ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md), previously "block, modify, and inject"; flavor set re-targeted 2026-08-14 by [ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md), previously two flavors; **the eBPF trace path removed 2026-08-28** by [ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md).)* As the primary scenario, its demo narrative must state its coverage boundary in the narrative itself — agent-to-LLM HTTPS is not enforced ([ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)) — and must not let *contained* be heard as *enforced* ([ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)). |
| Jan 2027 | Cilium flavor; SLIM group channels | Extend proven mediation to the last flavor, due **2027-01-29**: Cilium makes mediation a property of the cluster data plane instead of a per-workload sidecar, and is still gated on whether it can mediate or only observe (`gxf`). SLIM's **group-channel hub and moderator admission control** (`02j.2`) land here too — deferred out of December by ADR 0016, so L9 group episodes over SLIM are January, not December. |

## Active Epics

| Pri | Epic | Owner | Beads ID | Target | Status | Role |
|---|---|---|---|---|---|---|
| P1 | Cognition Engine integration | Jean | `ioc-scaling-enforcement-proxy-2my` | 2026-09-11 | Open | Specify and serve the Enforcement contract (`ioc.cf.enforcement.v1`): submitted item plus `Disposition`. |
| P1 | Control plane / operator | Corentin | `ioc-scaling-enforcement-proxy-9xf` | 2026-10-16 | Open | Bring Kubernetes MAS workloads under mediation through discovery, sidecar injection, and aggregation. **Split-owned at the child level** (2026-08-14): Corentin holds the operator and injection (`9xf.2`); Jean holds the black-box trace emit (`9xf.1`) — which since [ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) is the **Envoy + Wasm** path, the eBPF component having left December with `15c.1`'s date. |
| P1 | Request logging & audit | Rafael | `ioc-scaling-enforcement-proxy-06w` | 2026-10-30 | Open | Record submitted form, disposition, applied form, injected messages, reason, CE, and trace ID. |
| P1 | Enforcement proxy core | Jean | `ioc-scaling-enforcement-proxy-qmp` | 2026-11-13 | Open | Implement the shared mediation mechanism and apply `allow` / `block`. `modify` / `inject` deferred ([ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)). |
| P1 | Container supervisor flavor | Corentin | `ioc-scaling-enforcement-proxy-df5` | 2026-11-27 | Open | **December flavor 3 of 3** (was 2 of 3 until the ADR 0023 re-order). Bring a containerized MAS running without Kubernetes under the same `Disposition` contract, via a supervisor owning PID 1 in the agent's container. **Interception mode settled 2026-08-28** ([ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md), closing `df5.1`): **transparent netns redirect only**, the delegated env-var mode does not ship, and the flavor is unavailable where a host refuses the added capability. |
| P1 | Cognition Fabric integration (Enforcement node) | Jean | `ioc-scaling-enforcement-proxy-hck` | 2026-12-15 | Open | Be a fabric citizen: both CF contracts accepted by the CF T3, evidence reconstructable end-to-end, and no fabric read path. Rescoped 2026-07-30 from "consume Cognition Store and CF collective context". |
| P1 | L9 semantic enforcement | Corentin | `ioc-scaling-enforcement-proxy-fm0` | 2026-12-15 | Open | Carry dispositions over whole L9 interactions, not only isolated messages. |
| P1 | AgentBridge flavor (SLIM mediation endpoint) | Jean | `ioc-scaling-enforcement-proxy-02j` | 2026-12-15 | Open | **December flavor 1 of 3 — the default flavor and lead deliverable** since 2026-08-31 ([ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md)); pulled into December from January on 2026-08-14 ([ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)). Mediate MAS traffic carried over SLIM as a first-class SLIM application that terminates sessions on both sides and relays — MLS makes every network position payload-blind ([ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md)). **December bar: point-to-point and SLIMRPC only** (`02j.1`); group channels deferred (`02j.2`, 2027-01-29). **Coverage boundary settled 2026-08-28** ([ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md), closing `02j.6`): agent-to-LLM HTTPS is **not** mediated by this flavor and no composed HTTP position is supported alongside it, so complete configured-path coverage for a SLIM MAS is not claimed. **Two things now gate a December deliverable**: the transport discriminator and SLIM addressing in the Enforcement contract (`02j.5`, 2026-09-11, which also blocks `2my.1`), and the confidentiality trade of terminating MLS (`02j.4`, 2026-09-25). *Read "Three things … and which runtime hosts the mediator (`02j.3`, 2026-10-09)" until 2026-09-07, when [ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md) settled the runtime as **native Rust** and closed `02j.3` ahead of its date; [ADR 0028](decisions/0028-rust-is-the-data-plane-language.md) drew the wider boundary — the data path is Rust, the control plane and audit BFF stay Go — and [ADR 0029](decisions/0029-the-audit-journal-is-an-rpc-not-a-shared-database.md) made the journal an RPC so no adapter owns a schema. Neither the bar nor the date moved.* Rests on **AGNTCY**, external and not yet engaged (`8gt`, `P9`) — which since ADR 0023 gates the **lead** deliverable. **Renamed** 2026-08-31 by [ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md): the component is the **AgentBridge**, the SLIM instance of the mediation adapter. New optional child `02j.7` — the containment layer, dated 2027-01-29 and deliberately off the December path ([ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)). |
| P1 | Cilium flavor | Corentin | `ioc-scaling-enforcement-proxy-edg` | 2027-01-29 | Open | **The only January follow-on**, unchanged by ADR 0016. Scope and prove the Cilium-based deployment flavor for clusters standardized on Cilium. Still gated on whether Cilium can mediate or only observe (`gxf`). |
| P2 | Explorer UI (frontend) | Rafael | `ioc-scaling-enforcement-proxy-3sm` | 2026-12-15 | Open | Show mediated items, traces, and exactly what each disposition changed. |
| P2 | Deployments | Corentin | `ioc-scaling-enforcement-proxy-vpf` | 2026-12-15 | Open | Package the December deliverables — the **three flavors** (sidecar+Envoy, the container-supervisor base image, and the SLIM endpoint's deployment and control-plane configuration) plus the explorer UI, which is not a flavor. **The host eBPF propagator DaemonSet chart is not a December artifact** ([ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) — the proxy ships no eBPF loader). Only Cilium manifests follow into January; SDK distribution is unscheduled. |
| P2 | Reference demo - cognition-level guardrails on a MAS | Jean | `ioc-scaling-enforcement-proxy-58t` | 2026-12-15 | Open | Provide the small MAS demo vehicle for cognition-level guardrails. |

## Planned (Unscheduled)

Open epics with **no target date**. They are committed in direction and unscheduled in time; they
carry `priority: 3` so they do not compete with dated work in `bd ready`. Give one a due date to move
it into **Active Epics** — do not delete it.

| Pri | Epic | Owner | Beads ID | Status | Why unscheduled |
|---|---|---|---|---|---|
| P2 | CF trace ingestion - the Tracing contract (`ioc.cf.tracing.v1`) | Rafael | `ioc-scaling-enforcement-proxy-3dz` | Open, unscheduled | **Unscheduled 2026-08-31** by [ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md), from 2026-11-20. The whole tracing workstream left December, **the contract spec included** (`3dz.2`, from 2026-10-02) along with the white-box OTel path (`3dz.1`, M5). December carries **one** CF contract — Enforcement — and its evidence is the audit record (`06w`). `ioc.cf.tracing.v1` stays architecture of record with no date ([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md) — destination unchanged); this is **deferred, not dropped**. Dropped P1→P2 so it does not outrank dated work; whether it belongs at P3 alongside `ifh` is the schedule owner's call. **Carries a debt to CF, though not the one this row first claimed:** *corrected 2026-08-31* — `ioc.cf.tracing.v1` **is specified**, with generated stubs, on the unmerged branch `feat/cf-tracing-contract` (Rafael, 2026-08-25), so `3dz.2` is done-not-merged. Dependency `P2` is undated, and what CF is owed is a decision about a contract we have — merge and hand it over, or hold it with the workstream — rather than one we lack. CF planned against October either way. |
| P2 | Trace correlation - traceparent propagation | Rafael | `ioc-scaling-enforcement-proxy-15c` | Open, unscheduled | **Unscheduled 2026-08-31** by [ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md), from 2026-10-16, with `3dz`. The `traceparent` obligations remain in scope and architecture of record ([ADR 0003](decisions/0003-traceparent-propagation-in-scope.md) — preserve, create, forward, log) with no December date. **What did not leave:** `trace_id` stays in the *Enforcement* request as the join key ([ADR 0011](decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md)) and the audit record carries it — emission left, correlation identity did not. `15c.1` was already undated by [ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md). |
| P3 | Interceptor SDK data path | Rafael | `ioc-scaling-enforcement-proxy-ifh` | Open, unscheduled | Moved off the November date on 2026-07-30. It is the one flavor that is **cooperative rather than enforced** — the workload must adopt it, and it costs one implementation per language — so it proves adoption ergonomics, not the enforcement claim the December demo has to make. Its value is real but sequenced after a flavor that cannot be bypassed. Children `ifh.1` and `j3c.1`–`j3c.5` moved to P3 with it. |

## Critical Path

1. ~~Specify the two CF contracts~~ — **both now exist, and step 1 is reconciliation rather than
   specification.** *Corrected 2026-09-04.* Whether the proxy may ever decide locally (`x3h`) was
   settled 2026-08-12 by
   [ADR 0012](decisions/0012-the-proxy-only-applies-it-never-decides-locally.md). Since then:
   **Enforcement (`2my.1`) — CF published it.** `ioc.cf.enforcement.v1` ships in
   `github.com/cisco-eti/ioc-scale-cfn-svc`, pinned in `backend/go.mod` at **2026-08-21**, and
   `backend/pkg/cfenforcement` already calls `Enforcement.GetDisposition`. We consume CF's module
   rather than committing the proto, so nothing in this tree shows it. **Tracing (`3dz.2`) — we wrote
   it**, and it is done-not-merged on `feat/cf-tracing-contract` (see the `3dz` row above).
   So `2my.1` → `qmp.1` still **gates** the code, but on **four fields absent from a published `v1`**
   (`workspace_id`, an item-level key, the deciding CE's identity, and the transport discriminator
   `02j.5`) plus the `extra` key registry, which is ours alone and blocked by nobody — not on drafting
   a contract. Amending `v1` after six adapters generate against it is the cost to avoid, so this step
   is now *urgent-and-smaller* rather than *large*. See
   [`specs/enforcement-contract.md`](specs/enforcement-contract.md) and
   [`dependencies.md`](dependencies.md) P3.
2. Build the shared enforcement proxy core (`qmp`) and audit trail (`06w`). Since
   [ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md) this is
   almost the whole of every flavor: the **mediation adapter is the only per-flavor component**, so
   steps 3–5 add an adapter each and nothing beneath it.
3. Settle the **two** remaining AgentBridge gates — SLIM addressing in the contract (`02j.5`) and
   terminating MLS (`02j.4`) — then build the SLIMRPC relay (`02j.1`) —
   **December flavor 1 of 3**, point-to-point only. *The earlier 2026-09-07 runtime note is retained
   as history: it recorded native Rust in [ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md)
   and [ADR 0028](decisions/0028-rust-is-the-data-plane-language.md), both superseded on 2026-09-10 by
   [ADR 0030](decisions/0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md). The current
   AgentBridge target uses the shared Go core and SLIM bindings; `02j.3` remains closed ahead of its
   2026-10-09 date, and the journal remains an RPC to the Go controller
   ([ADR 0029](decisions/0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)).* This step carries the project's only external
   dependency (AGNTCY, `P9`) and its largest schedule risk (`8gt`). **Re-ordered to first on
   2026-08-31** by [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md): the
   AgentBridge is the default flavor, and building the non-HTTP adapter first is what makes `8pu`'s
   transport-neutral core structural rather than aspirational. It is also why `8gt` now gates the
   **lead** deliverable — read step 3 as the riskiest step, not the safest. **The Envoy filter remains
   the supported Go mediation path under ADR 0030.** A future Rust Proxy-Wasm mediation module is a
   separate feasibility item; it does not supersede the Go adapter, and `8pu` remains open on shared
   core/adapter integration rather than on finding a Rust Envoy host.
4. Bring Kubernetes workloads under mediation (`9xf.2`) while preserving trace context (`15c`) and
   emitting it into CF ingestion (`3dz`, integrated by `9xf.1`) — **December flavor 2 of 3**, serving
   the primary production substrate. The eBPF propagator is **not** part of this: ADR 0018 took it out
   of December, and `9xf.1`'s dead dependency on `15c.1` was removed on 2026-08-31.
5. Bring a no-Kubernetes MAS under the same contract (`df5`, `df5.2`) — **December flavor 3 of 3**,
   through the supervisor adapter, transparent-only per ADR 0017.
6. Get both CF contracts accepted by the CF T3, with trajectory context attached CF-side to the
   submitted item (`3dz`, `hck`, `2my.1`).
7. Demonstrate L9-level **block** with **audit-record evidence** in the UI (`06w`, `06w.1`, `fm0`,
   `3sm`, `58t`) — **primary scenario a SLIM MAS under the AgentBridge** since
   [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md). The audit record is the
   prototype's **only** evidence surface and nothing is emitted to CF ingestion
   ([ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)), so the
   demo must not claim end-to-end correlation into the fabric, and must not imply a
   white-box/black-box distinction that has nothing to show without tracing. *`modify` and `inject`
   deferred out of this step by [ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md);
   `58t.7` still carries its Kubernetes title, and re-titling it is a dated commitment left to the
   schedule owner.*
8. Package and harden for a mid-December prototype demo (`vpf`) — the three December flavors only.
9. **After December:** extend to Cilium (`edg`) in January on the abstraction proven in step 3; add
   SLIM's group-channel hub and moderator admission control (`02j.2`), deferred out of December by
   [ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md); land the
   optional **containment layer** beside the AgentBridge (`02j.7`,
   [ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)); build the
   **Hosted AgentBridge** mode (`02j.8`,
   [ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)) — mediation in-process inside
   AGNTCY's `agentbridge`, above MLS, which removes the confidentiality trade the relay pays and is
   gated on AGNTCY publishing a seam it does not publish today (`P11`); and **schedule
   the tracing workstream** (`3dz`, `15c`), which left December on 2026-08-31
   ([ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)) and is the
   largest thing now sitting unscheduled. None is on the critical path to the December demo; the
   interceptor SDK (`ifh`) remains unscheduled.

   One item here is **not** deferred work but a live question against December: `t5u`, filed
   2026-09-02 by [ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md). The
   AgentBridge's *Strong* non-bypassability rating rests on a SLIM subscription ACL that could not be
   found shipped, so it belongs on the `8gt` engagement agenda now rather than in January. Mediation
   is unaffected; the claim is what is at stake.

## Completed / Retired Epics

| Epic | Owner | Beads ID | Status | Outcome |
|---|---|---|---|---|
| Docs & charter realignment to the GATS architecture | Jean | `ioc-scaling-enforcement-proxy-4cp` | Closed | Documentation, ADRs, roadmap structure, and TOME ingest steering were realigned to the GATS architecture. |

## How To Regenerate

Use Beads or the JSONL export:

```bash
bd list --type=epic
```

For GitHub-only consumers, read `.beads/issues.jsonl` and select `issue_type: epic`. Do not pull in
tasks, risks, or discussion rows.
