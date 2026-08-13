# Actions

<!-- kind: generated · source of truth: Beads ready/open tasks -->

This page is a static snapshot of the next work to do, generated from Beads. It is intentionally
short: epics live in [`roadmap.md`](roadmap.md), status lives in [`status.md`](status.md), and durable
task state lives in Beads.

Snapshot date: **2026-07-30**.

## Generation Rules

Use Beads as the source of truth:

```bash
bd ready --json
bd blocked --json
```

- Include non-epic Beads rows that are ready now or directly unblock the roadmap.
- Exclude documentation-maintenance rows and closed rows.
- Group implementation work separately from decisions, risks, and project hygiene.
- Use Beads for title, priority, status, due date, parent epic, and blocker state.
- **Prefer the Beads `assignee` when one is set.** Fall back to the work domain only when it is
  empty: Architecture Proxy = Jean, L9 = Corentin, tracing and observability = Rafael. All L9 rows
  now carry an explicit assignee — see `ioc-scaling-enforcement-proxy-1jo`.
- If this page drifts, update Beads first, then regenerate the snapshot.

## Ready Implementation Tasks

| Pri | Task | Owner | Beads ID | Parent epic | Due | Why next |
|---|---|---|---|---|---|---|
| P1 | Specify the CF Tracing contract (`ioc.cf.tracing.v1`) | Jean | `ioc-scaling-enforcement-proxy-3dz.2` | `3dz` CF trace ingestion | 2026-11-20 | Now unblocked: no longer waits on `qmp.1`. Gates black-box propagation (`9xf.1`), and is implemented six times over. |
| P2 | Demo MAS scenario with a shared intent and an intentional misalignment | Jean | `ioc-scaling-enforcement-proxy-58t.1` | `58t` Reference demo | - | Gives the December demo a deterministic story and violation to enforce. |
| P2 | Minimal enforcement data-path: intercept, allow/block, traceparent | Jean | `ioc-scaling-enforcement-proxy-58t.2` | `58t` Reference demo | - | Provides the standalone demo path before the full Kubernetes stack exists. |

**Not listed here on purpose:** the **interceptor SDK** track (`ifh.1`, `j3c.1`–`j3c.6`) is ready but
unscheduled at P3 since the 2026-07-30 rebaseline — see *Planned (Unscheduled)* in
[`roadmap.md`](roadmap.md). It stays out of this snapshot until it gets a date. The **SLIM** (`02j`)
and **Cilium** (`edg`) flavors are dated **2027-01-29**, so their children are January work, not next
work.

## Decisions And Risks To Resolve

| Pri | Item | Beads ID | Owner | Why next |
|---|---|---|---|---|
| P1 | Confirm the p95 latency budget for live mediation | `ioc-scaling-enforcement-proxy-bpj` | Jean | Bounds synchronous CE calls and fail-open/fail-closed behavior. |
| ~~P1~~ | ~~Decide whether the proxy may ever decide locally, or only apply CE dispositions~~ | `ioc-scaling-enforcement-proxy-x3h` | Jean | **Settled 2026-08-12** by [ADR 0012](decisions/0012-the-proxy-only-applies-it-never-decides-locally.md) — the proxy only applies, it never decides. Bead closed. The head of the critical path is now `2my.1`. |
| P1 | Define audit requirements for modify/inject correctness | `ioc-scaling-enforcement-proxy-9fx` | Jean | Prevents silent corruption when the proxy amends an L9 interaction. |
| P2 | Version the submit contract independently from the evolving L9 schema | `ioc-scaling-enforcement-proxy-ses` | Corentin | Keeps L9 schema churn from breaking every data path. |
| P2 | Draw the shared mediation abstraction before Envoy, Cilium, the supervisor, and SLIM diverge | `ioc-scaling-enforcement-proxy-8pu` | Jean | Avoids duplicate submit/apply logic across deployment flavors — four non-SDK data paths now. **The rebaseline raises its value:** December builds two flavors and January reuses them, so the abstraction must be right by `df5`, not by `edg`. |
| P2 | Decide where white-box OTel spans map onto `ioc.cf.tracing.v1` | `ioc-scaling-enforcement-proxy-4hf` | Rafael | Determines whether white-box adopters keep their existing OTel pipeline, and whether the two operating models share one emit implementation. |

## Near-Term Blocked Work

| Pri | Blocked task | Owner | Beads ID | Waiting on |
|---|---|---|---|---|
| P1 | Specify the Enforcing CF API contract (Enforcement, `ioc.cf.enforcement.v1`) | Jean | `ioc-scaling-enforcement-proxy-2my.1` | — (**now the head of the critical path**; `x3h` settled by ADR 0012) |
| P1 | Bootstrap backend Go module & Envoy L7 filter skeleton | Jean | `ioc-scaling-enforcement-proxy-qmp.1` | `2my.1` |
| P1 | Sidecar injection + black-box trace propagation into CF ingestion | Jean | `ioc-scaling-enforcement-proxy-9xf.1` | `qmp.1`, `3dz.2` |
| P1 | Apply block, modify, and inject on a live L9 interaction | Jean | `ioc-scaling-enforcement-proxy-qmp.2` | `2my.1` |
| P1 | White-box OpenTelemetry SDK trace path | Rafael | `ioc-scaling-enforcement-proxy-3dz.1` | `9xf.1`, `3dz.2` |
| P3 | Interceptor SDK mediated interaction with no cluster | Jean | `ioc-scaling-enforcement-proxy-ifh.1` | `2my.1` — and a schedule; `ifh` is unscheduled |

## Project Hygiene

No open hygiene work. All three items closed on 2026-07-30 — see *Resolved* below.

## Resolved

| Pri | Task | Owner | Beads ID | Outcome |
|---|---|---|---|---|
| P2 | GitHub Action: sync Beads issues to GitHub Issues | Rafael | `ioc-scaling-enforcement-proxy-5uh` | Closed — curated Beads→GitHub workflow, sync helper, and link reconciliation implemented and validated. |
| P3 | Install Beads git hooks so `.beads/issues.jsonl` is refreshed automatically | Rafael | `ioc-scaling-enforcement-proxy-11l` | Closed — `scripts/install-beads-hooks.sh` plus the versioned `.beads-hooks/` chain, verified from a fresh bootstrap. |
| P3 | Add docs/Beads consistency checks once implementation begins | Rafael | `ioc-scaling-enforcement-proxy-our` | Closed — the **Docs and Beads consistency** workflow now validates JSONL shape, generated-doc markers, links/anchors, and the TOME heading contracts. |
