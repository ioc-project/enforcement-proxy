# Status

<!-- kind: generated · source of truth: Beads (.beads/issues.jsonl) -->

This page is a generated snapshot of the current Beads state. It is intentionally short; long-term
planning belongs in [`roadmap.md`](roadmap.md), risks in [`issues.md`](issues.md), decisions in
[`decision-log.md`](decision-log.md), and next-task detail in [`actions.md`](actions.md).

Snapshot date: **2026-09-14**

## Summary

Health: **blocked**. There are 18 blocked issues, including the P1 Enforcement-contract
reconciliation (`2my.1`), due 2026-09-11 and gating the live apply path. The December prototype
target remains **2026-12-15**.

Next milestone: **M2 — Reconcile `ioc.cf.enforcement.v1` against CF's published v1 and raise the
field gaps** (`2my.1`, due 2026-09-11; overdue and blocked).

## Recently Completed

| Item | Outcome | Beads ID |
|---|---|---|
| Fix Envoy journal healthcheck panic | Metrics callbacks are safe during journal teardown; unit and Compose E2E tests verified. | `v77` |
| Bootstrap Go Envoy mediation foundation | Go Envoy prototype and mediation foundation retained as the supported path under ADR 0030. | `qmp.1` |
| Async buffered audit journal | Journal delivery is bounded, retried asynchronously, and does not gate enforcement. | `jvd`, `oc3` |
| Decide AgentBridge runtime | Superseded native-Rust choice; current target is Go with SLIM bindings (ADR 0030). | `02j.3` |

## At Risk

| Risk | Severity | Owner | Beads ID |
|---|---|---|---|
| Enforcement contract field gaps block downstream implementation | P1 | Rafael | `2my.1` |
| SLIM is the December lead flavor but AGNTCY engagement is not open | P1 / high | Jean | `8gt` |
| Shared mediation abstraction may diverge across flavors | P1 / high | Jean | `8pu` |
| Live-path latency budget is not agreed | P1 | Jean | `bpj` |
| AgentBridge non-bypassability depends on an unverified SLIM subscription ACL | P2 / high | Jean | `t5u` |
| Supervisor `block` form is unspecified and contradictory across docs | P2 | Jean | `x8v` |

## Open Decisions And Asks

| Topic | Owner | Beads ID |
|---|---|---|
| SLIM addressing and transport discriminator in Enforcement | Rafael | `02j.5` |
| Confidentiality trade of terminating MLS | Jean | `02j.4` |
| Whether Cilium mediates or only observes | Corentin | `gxf` |
| Whether CF should expose a `GetInfo` RPC | Rafael | `4t7` |
| OTel spans to `ioc.cf.tracing.v1` mapping | Rafael | `4hf` |
| Supervisor transport-native `block` form | Jean | `x8v` |

## Ready Next

| Work | Priority | Due | Beads ID |
|---|---|---|---|
| Define AuditRecord v1 schema and TraceItem parity | P1 | — | `06w.1` |
| Operator discovery and sidecar injection | P1 | 2026-10-16 | `9xf.2` |
| Open AGNTCY engagement for SLIM | P1 | 2026-09-25 | `8gt` |
| Carry transport discriminator and SLIM addressing | P1 | 2026-09-11 (overdue) | `02j.5` |
| Set the CF aggregate-verdict timeout | P1 | — | `2my.6` |

## Source And Generation Notes

The snapshot is derived from `.beads/issues.jsonl`, using each issue's `status`, `priority`,
`due_at`, `labels`, `close_reason`, `dependencies`, and `updated_at`. A health of `blocked` means a
critical-path item has unmet dependencies; risks and open asks are selected from Beads labels and
titles; ready work comes from `bd ready`.
