# Roadmap

<!-- kind: generated · source of truth: Beads epics (.beads/issues.jsonl) -->

This roadmap is a static snapshot generated from Beads **epic** rows only. Ignore ordinary issues,
tasks, risks, and discussion rows when generating this page; they belong in `issues.md`,
`discussions.md`, `status.md`, or `actions.md`.

## Intent

Deliver a working **Enforcement Proxy prototype and demo in mid-December 2026**. The demo proves the
project's central claim: CASA and Detective Investigations cannot enforce on a MAS until this proxy
is in path.

The proxy mediates L9 conversations and tool calls, submits each item to the Enforcing Cognition
Fabric APIs, receives a `Disposition` (`allow` and `block` in the initial delivery; `modify` and
`inject` deferred to a later review, [ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)), applies it, records
what happened, and emits the correlated trace into CF ingestion. Two contracts, both against CF:
**Enforcement** (`ioc.cf.enforcement.v1`) and **Tracing** (`ioc.cf.tracing.v1`).

**Six flavors exist; December carries three.** Re-targeted 2026-08-14 by
[ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md): the December
prototype carries the **Kubernetes flavor** (sidecar + Envoy filter, brought under mediation by the
control plane — `qmp`, `9xf`), the **container supervisor flavor** (`df5`), and the **SLIM mediation
endpoint** (`02j`), pulled in from January. Only the **Cilium flavor** (`edg`) remains
in **January 2027**; the **interceptor SDK** (`ifh`) is planned but unscheduled — see *Planned
(Unscheduled)*.

**The eBPF black-box trace path is no longer a December deliverable.** Amended 2026-08-28 by
[ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md): the proxy ships no
privileged eBPF loader, propagation has no passive form, and so `15c.1` loses its date rather than
being rescoped into a deliverable contingent on cluster tooling the project neither ships nor
requires. December's black-box correlation is carried by the **Envoy filter and Wasm injector**
alone, which `architecture.md` already held sufficient on the sidecar flavor. `9xf.1` (M3) survives
and still integrates black-box propagation into CF ingestion — without the eBPF component its title
still names. The three-flavor claim above is untouched.

What keeps the mid-December date credible is no longer the flavor count but the **narrowed bar per
flavor**: the supervisor ships **transparent interception only** — the delegated mode does not ship
at all ([ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md)) — and
SLIM ships point-to-point and SLIMRPC only, with group channels deferred (`02j.2`) and agent-to-LLM
HTTPS explicitly outside its coverage boundary
([ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)). The trade is
deliberate — pulling SLIM forward proves the enforcement loop on the transport L9 names as its
exemplar, at the cost of putting an **external dependency (AGNTCY, `P9`) on the December critical
path** with no engagement yet opened (`8gt`).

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
  architecture, the **sidecar + Envoy** and **SLIM** flavors and the black-box trace path (no longer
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
| Oct 2026 | Trace correlation; CF Tracing contract; Control plane / operator; Request logging & audit | Make mediated traffic traceable, deployable, and reconstructable. The Tracing contract (`ioc.cf.tracing.v1`) lands here because black-box propagation has no emit target until it does. |
| Nov 2026 | Enforcement proxy core; CF trace ingestion; Container supervisor flavor; SLIMRPC relay (`02j.1`) | Prove the core mediate-submit-apply loop on the **three December flavors** — Kubernetes (sidecar + Envoy), the container supervisor, and the SLIM mediation endpoint — plus the ingestion path. The shared mediation abstraction (`8pu`) is drawn here and must now be **transport-neutral by SLIM, not by Cilium**: it has to cross the HTTP/non-HTTP boundary inside December rather than after it. |
| Early Dec 2026 | Integration and demo hardening | Stabilize the end-to-end prototype pieces against the epic acceptance conditions. |
| **2026-12-15** | Integrated prototype + demo | Run the Kubernetes MAS demo with at least one CE exercising **block**. **Three flavors in scope, not six**, each to a narrowed bar. *(Re-targeted 2026-08-12 by [ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md), previously "block, modify, and inject"; flavor set re-targeted 2026-08-14 by [ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md), previously two flavors; **the eBPF trace path removed 2026-08-28** by [ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md).)* The SLIM scenario's demo narrative must state its coverage boundary — agent-to-LLM HTTPS is not enforced ([ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)). |
| Jan 2027 | Cilium flavor; SLIM group channels | Extend proven mediation to the last flavor, due **2027-01-29**: Cilium makes mediation a property of the cluster data plane instead of a per-workload sidecar, and is still gated on whether it can mediate or only observe (`gxf`). SLIM's **group-channel hub and moderator admission control** (`02j.2`) land here too — deferred out of December by ADR 0016, so L9 group episodes over SLIM are January, not December. |

## Active Epics

| Pri | Epic | Owner | Beads ID | Target | Status | Role |
|---|---|---|---|---|---|---|
| P1 | Cognition Engine integration | Jean | `ioc-scaling-enforcement-proxy-2my` | 2026-09-11 | Open | Specify and serve the Enforcement contract (`ioc.cf.enforcement.v1`): submitted item plus `Disposition`. |
| P1 | Trace correlation - traceparent propagation | Rafael | `ioc-scaling-enforcement-proxy-15c` | 2026-10-16 | Open | Preserve/create/forward/log W3C trace context so MAS interactions are followable end to end. |
| P1 | Control plane / operator | Corentin | `ioc-scaling-enforcement-proxy-9xf` | 2026-10-16 | Open | Bring Kubernetes MAS workloads under mediation through discovery, sidecar injection, and aggregation. **Split-owned at the child level** (2026-08-14): Corentin holds the operator and injection (`9xf.2`); Jean holds the black-box trace emit (`9xf.1`) — which since [ADR 0018](decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) is the **Envoy + Wasm** path, the eBPF component having left December with `15c.1`'s date. |
| P1 | Request logging & audit | Rafael | `ioc-scaling-enforcement-proxy-06w` | 2026-10-30 | Open | Record submitted form, disposition, applied form, injected messages, reason, CE, and trace ID. |
| P1 | Enforcement proxy core | Jean | `ioc-scaling-enforcement-proxy-qmp` | 2026-11-13 | Open | Implement the shared mediation mechanism and apply `allow` / `block`. `modify` / `inject` deferred ([ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)). |
| P1 | CF trace ingestion - the Tracing contract (`ioc.cf.tracing.v1`) | Rafael | `ioc-scaling-enforcement-proxy-3dz` | 2026-11-20 | Open | Specify the emit-only Tracing contract and emit correlated traces into CF ingestion in both operating models. Replaces the retired *OXP integration* framing ([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)). |
| P1 | Container supervisor flavor | Corentin | `ioc-scaling-enforcement-proxy-df5` | 2026-11-27 | Open | **December flavor 2 of 3.** Bring a containerized MAS running without Kubernetes under the same `Disposition` contract, via a supervisor owning PID 1 in the agent's container. **Interception mode settled 2026-08-28** ([ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md), closing `df5.1`): **transparent netns redirect only**, the delegated env-var mode does not ship, and the flavor is unavailable where a host refuses the added capability. |
| P1 | Cognition Fabric integration (Enforcement node) | Jean | `ioc-scaling-enforcement-proxy-hck` | 2026-12-15 | Open | Be a fabric citizen: both CF contracts accepted by the CF T3, evidence reconstructable end-to-end, and no fabric read path. Rescoped 2026-07-30 from "consume Cognition Store and CF collective context". |
| P1 | L9 semantic enforcement | Corentin | `ioc-scaling-enforcement-proxy-fm0` | 2026-12-15 | Open | Carry dispositions over whole L9 interactions, not only isolated messages. |
| P1 | SLIM mediation endpoint flavor | Jean | `ioc-scaling-enforcement-proxy-02j` | 2026-12-15 | Open | **December flavor 3 of 3**, pulled in from January on 2026-08-14 ([ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)). Mediate MAS traffic carried over SLIM as a first-class SLIM application that terminates sessions on both sides and relays — MLS makes every network position payload-blind ([ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md)). **December bar: point-to-point and SLIMRPC only** (`02j.1`); group channels deferred (`02j.2`, 2027-01-29). **Coverage boundary settled 2026-08-28** ([ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md), closing `02j.6`): agent-to-LLM HTTPS is **not** mediated by this flavor and no composed HTTP position is supported alongside it, so complete configured-path coverage for a SLIM MAS is not claimed. Three things now gate a December deliverable: the transport discriminator and SLIM addressing in the Enforcement contract (`02j.5`, 2026-09-11, which also blocks `2my.1`), the confidentiality trade of terminating MLS (`02j.4`, 2026-09-25), and which runtime hosts the mediator (`02j.3`, 2026-10-09). Rests on **AGNTCY**, external and not yet engaged (`8gt`, `P9`). |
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
| P3 | Interceptor SDK data path | Rafael | `ioc-scaling-enforcement-proxy-ifh` | Open, unscheduled | Moved off the November date on 2026-07-30. It is the one flavor that is **cooperative rather than enforced** — the workload must adopt it, and it costs one implementation per language — so it proves adoption ergonomics, not the enforcement claim the December demo has to make. Its value is real but sequenced after a flavor that cannot be bypassed. Children `ifh.1` and `j3c.1`–`j3c.5` moved to P3 with it. |

## Critical Path

1. Specify the two CF contracts — whether the proxy may ever decide locally (`x3h`) was settled
   2026-08-12 by [ADR 0012](decisions/0012-the-proxy-only-applies-it-never-decides-locally.md):
   Enforcement (`2my.1`, under `2my`) and Tracing (`3dz.2`, under `3dz`). Since the 2026-07-30
   rebaseline these **gate** the code: `2my.1` → `qmp.1` (`x3h` settled, ADR 0012).
2. Build the shared enforcement proxy core (`qmp`) and audit trail (`06w`).
3. Bring Kubernetes workloads under mediation (`9xf.2`) while preserving trace context (`15c`) and
   emitting it into CF ingestion (`3dz`), including the **eBPF black-box propagator** (`15c.1`,
   integrated by `9xf.1`). This is **December flavor 1 of 3**.
4. Draw the shared mediation abstraction (`8pu`) before the supervisor is built, then bring a
   no-Kubernetes MAS under the same contract (`df5`) — **December flavor 2 of 3**. Since 2026-08-14
   the abstraction must be **transport-neutral by SLIM rather than by Cilium** (`8pu`), because the
   third December flavor is not on HTTP at all.
5. Settle the three SLIM gates — SLIM addressing in the contract (`02j.5`), terminating MLS
   (`02j.4`) and the mediator runtime (`02j.3`) — then build the SLIMRPC relay (`02j.1`) —
   **December flavor 3 of 3**, point-to-point only. This step carries the project's only external
   dependency (AGNTCY, `P9`) and its largest schedule risk (`8gt`).
6. Get both CF contracts accepted by the CF T3, with trajectory context attached CF-side to the
   submitted item (`3dz`, `hck`, `2my.1`).
7. Demonstrate L9-level **block** with UI evidence (`fm0`, `3sm`, `58t`). *`modify` and `inject`
   deferred out of this step by [ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md).*
8. Package and harden for a mid-December prototype demo (`vpf`) — the three December flavors only.
9. **After December:** extend to Cilium (`edg`) in January on the abstraction proven in step 4, and
   add SLIM's group-channel hub and moderator admission control (`02j.2`), deferred out of December
   by [ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md). Neither
   is on the critical path to the December demo; the interceptor SDK (`ifh`) remains unscheduled.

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
