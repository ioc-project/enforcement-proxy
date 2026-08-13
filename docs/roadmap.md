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

**Six flavors exist; December carries two.** Rebaselined 2026-07-30: the December prototype target is
the **Kubernetes flavor** (sidecar + Envoy filter, brought under mediation by the control plane —
`qmp`, `9xf`) and the **container supervisor flavor** (`df5`). The **SLIM mediation endpoint** (`02j`)
and the **Cilium flavor** (`edg`) follow in **January 2027**. The **interceptor SDK** (`ifh`) is
planned but unscheduled — see *Planned (Unscheduled)*. Sequencing the flavors this way keeps the
mid-December date credible: two flavors prove the mediation abstraction, and the remaining ones reuse
it rather than race it.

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
- **Prefer the Beads `assignee` when one is set.** Fall back to the epic domain only when it is
  empty: Architecture Proxy = Jean, L9 = Corentin, tracing and observability = Rafael. The L9 rows
  (`fm0`, `ses`, `7zk`) now carry `assignee: copasseron`, so they no longer rely on the fallback —
  see `ioc-scaling-enforcement-proxy-1jo`.
- The integrated delivery target is **2026-12-15**, with earlier epic dates preserving integration
  and demo-hardening buffer. Epics dated **2027-01-29** are the January follow-on flavors and are
  deliberately outside the December prototype.

## Delivery Shape

| Window | Epic focus | Delivery intent |
|---|---|---|
| Sep 2026 | Cognition Engine integration | Specify the Enforcing CF API contract (`ioc.cf.enforcement.v1`). This is the highest-leverage dependency because every data path implements it. |
| Oct 2026 | Trace correlation; CF Tracing contract; Control plane / operator; Request logging & audit | Make mediated traffic traceable, deployable, and reconstructable. The Tracing contract (`ioc.cf.tracing.v1`) lands here because black-box propagation has no emit target until it does. |
| Nov 2026 | Enforcement proxy core; CF trace ingestion; Container supervisor flavor | Prove the core mediate-submit-apply loop on the **two December flavors** — Kubernetes (sidecar + Envoy) and the container supervisor — plus the ingestion path. The shared mediation abstraction (`8pu`) is drawn here, because January's flavors reuse it. |
| Early Dec 2026 | Integration and demo hardening | Stabilize the end-to-end prototype pieces against the epic acceptance conditions. |
| **2026-12-15** | Integrated prototype + demo | Run the Kubernetes MAS demo with at least one CE exercising **block**. Two flavors in scope, not six. *(Re-targeted 2026-08-12 by [ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md); previously "block, modify, and inject".)* |
| Jan 2027 | SLIM mediation endpoint flavor; Cilium flavor | Extend proven mediation to the two follow-on flavors, both due **2027-01-29**. Each is a distinct position rather than a variant: SLIM must terminate MLS sessions on both sides because every network position is payload-blind (ADR 0010), and Cilium makes mediation a property of the cluster data plane instead of a per-workload sidecar. |

## Active Epics

| Pri | Epic | Owner | Beads ID | Target | Status | Role |
|---|---|---|---|---|---|---|
| P1 | Cognition Engine integration | Jean | `ioc-scaling-enforcement-proxy-2my` | 2026-09-11 | Open | Specify and serve the Enforcement contract (`ioc.cf.enforcement.v1`): submitted item plus `Disposition`. |
| P1 | Trace correlation - traceparent propagation | Rafael | `ioc-scaling-enforcement-proxy-15c` | 2026-10-16 | Open | Preserve/create/forward/log W3C trace context so MAS interactions are followable end to end. |
| P1 | Control plane / operator | Jean | `ioc-scaling-enforcement-proxy-9xf` | 2026-10-16 | Open | Bring Kubernetes MAS workloads under mediation through discovery, sidecar injection, and aggregation. |
| P1 | Request logging & audit | Jean | `ioc-scaling-enforcement-proxy-06w` | 2026-10-30 | Open | Record submitted form, disposition, applied form, injected messages, reason, CE, and trace ID. |
| P1 | Enforcement proxy core | Jean | `ioc-scaling-enforcement-proxy-qmp` | 2026-11-13 | Open | Implement the shared mediation mechanism and apply `allow` / `block`. `modify` / `inject` deferred ([ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md)). |
| P1 | CF trace ingestion - the Tracing contract (`ioc.cf.tracing.v1`) | Rafael | `ioc-scaling-enforcement-proxy-3dz` | 2026-11-20 | Open | Specify the emit-only Tracing contract and emit correlated traces into CF ingestion in both operating models. Replaces the retired *OXP integration* framing ([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)). |
| P1 | Container supervisor flavor | Jean | `ioc-scaling-enforcement-proxy-df5` | 2026-11-27 | Open | **December flavor 2 of 2.** Bring a containerized MAS running without Kubernetes under the same `Disposition` contract, via a supervisor owning PID 1 in the agent's container. Interception mode (delegated vs transparent) is open — `df5.1`. |
| P1 | Cognition Fabric integration (Enforcement node) | Jean | `ioc-scaling-enforcement-proxy-hck` | 2026-12-15 | Open | Be a fabric citizen: both CF contracts accepted by the CF T3, evidence reconstructable end-to-end, and no fabric read path. Rescoped 2026-07-30 from "consume Cognition Store and CF collective context". |
| P1 | L9 semantic enforcement | Corentin | `ioc-scaling-enforcement-proxy-fm0` | 2026-12-15 | Open | Carry dispositions over whole L9 interactions, not only isolated messages. |
| P1 | SLIM mediation endpoint flavor | Jean | `ioc-scaling-enforcement-proxy-02j` | 2027-01-29 | Open | **January follow-on.** Mediate MAS traffic carried over SLIM as a first-class SLIM application that terminates sessions on both sides and relays — MLS makes every network position payload-blind ([ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md)). Two things to settle first: which runtime hosts the mediator (`02j.3`) and the confidentiality trade of terminating MLS (`02j.4`). |
| P1 | Cilium flavor | Jean | `ioc-scaling-enforcement-proxy-edg` | 2027-01-29 | Open | **January follow-on.** Scope and prove the Cilium-based deployment flavor for clusters standardized on Cilium. Still gated on whether Cilium can mediate or only observe (`gxf`). |
| P2 | Explorer UI (frontend) | Jean | `ioc-scaling-enforcement-proxy-3sm` | 2026-12-15 | Open | Show mediated items, traces, and exactly what each disposition changed. |
| P2 | Deployments | Jean | `ioc-scaling-enforcement-proxy-vpf` | 2026-12-15 | Open | Package the December flavors — sidecar+Envoy, eBPF, explorer, and the container-supervisor base image. Cilium and SLIM manifests follow their epics into January; SDK distribution is unscheduled. |
| P2 | Reference demo - cognition-level guardrails on a MAS | Jean | `ioc-scaling-enforcement-proxy-58t` | 2026-12-15 | Open | Provide the small MAS demo vehicle for cognition-level guardrails. |

## Planned (Unscheduled)

Open epics with **no target date**. They are committed in direction and unscheduled in time; they
carry `priority: 3` so they do not compete with dated work in `bd ready`. Give one a due date to move
it into **Active Epics** — do not delete it.

| Pri | Epic | Owner | Beads ID | Status | Why unscheduled |
|---|---|---|---|---|---|
| P3 | Interceptor SDK data path | Jean | `ioc-scaling-enforcement-proxy-ifh` | Open, unscheduled | Moved off the November date on 2026-07-30. It is the one flavor that is **cooperative rather than enforced** — the workload must adopt it, and it costs one implementation per language — so it proves adoption ergonomics, not the enforcement claim the December demo has to make. Its value is real but sequenced after a flavor that cannot be bypassed. Children `ifh.1` and `j3c.1`–`j3c.5` moved to P3 with it. |

## Critical Path

1. Specify the two CF contracts — whether the proxy may ever decide locally (`x3h`) was settled
   2026-08-12 by [ADR 0012](decisions/0012-the-proxy-only-applies-it-never-decides-locally.md):
   Enforcement (`2my.1`, under `2my`) and Tracing (`3dz.2`, under `3dz`). Since the 2026-07-30
   rebaseline these **gate** the code: `2my.1` → `qmp.1` (`x3h` settled, ADR 0012).
2. Build the shared enforcement proxy core (`qmp`) and audit trail (`06w`).
3. Bring Kubernetes workloads under mediation (`9xf`) while preserving trace context (`15c`) and
   emitting it into CF ingestion (`3dz`). This is **December flavor 1 of 2**.
4. Draw the shared mediation abstraction (`8pu`) before the supervisor is built, then bring a
   no-Kubernetes MAS under the same contract (`df5`) — **December flavor 2 of 2**. The abstraction is
   what lets January's flavors reuse the core instead of reimplementing submit-and-apply.
5. Get both CF contracts accepted by the CF T3, with trajectory context attached CF-side to the
   submitted item (`3dz`, `hck`, `2my.1`).
6. Demonstrate L9-level **block** with UI evidence (`fm0`, `3sm`, `58t`). *`modify` and `inject`
   deferred out of this step by [ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md).*
7. Package and harden for a mid-December prototype demo (`vpf`) — the two December flavors only.
8. **After December:** extend to SLIM (`02j`) and Cilium (`edg`) in January, each on the abstraction
   proven in step 4. Neither is on the critical path to the December demo.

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
