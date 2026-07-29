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
Fabric APIs, receives a `Disposition` (`allow`, `block`, `modify`, `inject`), applies it, and records
what happened.

## Generation Rules

Read `.beads/issues.jsonl` and select only rows with `issue_type: epic`.

- Include open epics in the active roadmap.
- Include closed epics only in **Completed / Retired Epics**.
- Ignore child tasks and issue-log rows completely.
- Use Beads for title, priority, status, due date, labels, and close reason.
- Use each epic description for the role and done condition.
- Derive area owner from the epic domain: Architecture Proxy = Jean, L9 = Corentin, OXP = Rafael.
- The integrated delivery target is **2026-12-15**, with earlier epic dates preserving integration
  and demo-hardening buffer.

## Delivery Shape

| Window | Epic focus | Delivery intent |
|---|---|---|
| Sep 2026 | Cognition Engine integration | Specify the Enforcing CF API contract. This is the highest-leverage dependency because every data path implements it. |
| Oct 2026 | Trace correlation; Control plane / operator; Request logging & audit | Make mediated traffic traceable, deployable, and reconstructable. |
| Nov 2026 | Enforcement proxy core; OXP integration; Interceptor SDK; Cilium flavor | Prove the core mediate-submit-apply loop across the main deployment flavors and observability path. |
| Early Dec 2026 | Integration and demo hardening | Stabilize the end-to-end prototype pieces against the epic acceptance conditions. |
| **2026-12-15** | Integrated prototype + demo | Run the Kubernetes MAS demo with at least one CE exercising block, modify, and inject. |

## Active Epics

| Pri | Epic | Owner | Beads ID | Target | Status | Role |
|---|---|---|---|---|---|---|
| P1 | Cognition Engine integration | Jean | `ioc-scaling-enforcement-proxy-2my` | 2026-09-11 | Open | Specify and serve the Enforcing CF API contract: submitted item plus `Disposition`. |
| P1 | Trace correlation - traceparent propagation | Rafael | `ioc-scaling-enforcement-proxy-15c` | 2026-10-16 | Open | Preserve/create/forward/log W3C trace context so MAS interactions are followable end to end. |
| P1 | Control plane / operator | Jean | `ioc-scaling-enforcement-proxy-9xf` | 2026-10-16 | Open | Bring Kubernetes MAS workloads under mediation through discovery, sidecar injection, and aggregation. |
| P1 | Request logging & audit | Jean | `ioc-scaling-enforcement-proxy-06w` | 2026-10-30 | Open | Record submitted form, disposition, applied form, injected messages, reason, CE, and trace ID. |
| P1 | Enforcement proxy core | Jean | `ioc-scaling-enforcement-proxy-qmp` | 2026-11-13 | Open | Implement the shared mediation mechanism and apply `allow` / `block` / `modify` / `inject`. |
| P1 | OXP integration - cognitive observability & enrichment | Rafael | `ioc-scaling-enforcement-proxy-3dz` | 2026-11-20 | Open | Emit correlated traces to OXP and consume OXP trajectories to enrich enforcement submissions. |
| P1 | Interceptor SDK data path | Jean | `ioc-scaling-enforcement-proxy-ifh` | 2026-11-20 | Open | Provide the cooperative dev/test path and adoption accelerator with the same `Disposition` contract. |
| P1 | Cilium flavor | Jean | `ioc-scaling-enforcement-proxy-edg` | 2026-11-27 | Open | Scope and prove the Cilium-based deployment flavor for clusters standardized on Cilium. |
| P1 | Cognition Fabric integration (Enforcement node) | Jean | `ioc-scaling-enforcement-proxy-hck` | 2026-12-15 | Open | Consume Cognition Store and CF collective context as signals for enforcement. |
| P1 | L9 semantic enforcement | Corentin | `ioc-scaling-enforcement-proxy-fm0` | 2026-12-15 | Open | Carry dispositions over whole L9 interactions, not only isolated messages. |
| P2 | Explorer UI (frontend) | Jean | `ioc-scaling-enforcement-proxy-3sm` | 2026-12-15 | Open | Show mediated items, traces, and exactly what each disposition changed. |
| P2 | Deployments | Jean | `ioc-scaling-enforcement-proxy-vpf` | 2026-12-15 | Open | Package sidecar+Envoy, Cilium, eBPF, explorer, and SDK distribution paths. |
| P2 | Reference demo - cognition-level guardrails on a MAS | Jean | `ioc-scaling-enforcement-proxy-58t` | 2026-12-15 | Open | Provide the small MAS demo vehicle for cognition-level guardrails. |

## Critical Path

1. Specify the Enforcing CF API contract (`2my`).
2. Build the shared enforcement proxy core (`qmp`) and audit trail (`06w`).
3. Bring Kubernetes workloads under mediation (`9xf`) while preserving trace context (`15c`).
4. Integrate OXP trajectories and CF/Cognition Store context (`3dz`, `hck`).
5. Demonstrate L9-level block, modify, and inject with UI evidence (`fm0`, `3sm`, `58t`).
6. Package and harden for a mid-December prototype demo (`vpf`).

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
