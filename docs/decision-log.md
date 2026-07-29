# Decision Log

<!-- kind: dynamic · source of truth: GitHub — docs/decisions/NNNN-*.md (decided) + docs/discussions.md (pending) -->

Every project and team decision, **pending and decided**, in one place.

This file is an **index, not the record**. It is assembled from two sources:

- **Decided** → the numbered ADRs in [`decisions/`](decisions/README.md). Each ADR is the full
  record: `Status`, `Context`, `Decision`, `Consequences`.
- **Pending** → the open topics in [`discussions.md`](discussions.md), each tracked as a Beads
  issue labeled `discussion`.

A decision moves from Pending to Decided by becoming a numbered ADR. Superseding decisions
reference what they replace; nothing is deleted.

## Decided

| # | Decision | Status | Date | Owner | Record |
|---|---|---|---|---|---|
| 0001 | The proxy **mediates** L9 conversations and tool calling and applies a `Disposition` (allow / block / **modify** / **inject**) obtained through the Enforcing Cognition Fabric APIs | Accepted | 2026-07-29 | Jean | [ADR 0001](decisions/0001-mediation-and-disposition-at-the-mas-boundary.md) |
| 0002 | **eBPF and Envoy filters are the black-box trace-propagation path to OXP**, and are not the disposition authority | Accepted | 2026-07-29 | Jean | [ADR 0002](decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) |
| 0003 | W3C `traceparent` propagation is in scope: preserve → create → forward → log | Accepted | 2026-07-28 | Jean | [ADR 0003](decisions/0003-traceparent-propagation-in-scope.md) |
| 0004 | A Cognition Engine is an **out-of-process gRPC service** reached through the Enforcing tier, not code inside the proxy | Accepted | 2026-07-28 | Jean | [ADR 0004](decisions/0004-cognition-engine-is-an-out-of-process-grpc-service.md) |
| 0005 | The proxy is the **Enforcement node of the IoC Cognition Fabric**, with L9 and OXP as the core it builds on | Accepted | 2026-07-28 | Jean | [ADR 0005](decisions/0005-enforcement-node-of-the-ioc-cognition-fabric.md) |
| 0006 | Initial project structure is a **README-first skeleton** mirroring the legacy layout | Accepted | 2026-07-28 | Jean | [ADR 0006](decisions/0006-initial-project-structure.md) |
| 0007 | **Four deployment flavors** — sidecar + Envoy filter (default), eBPF, **Cilium**, and **interceptor SDK** — all implementing one `Disposition` contract; Kubernetes is the primary target and the SDK is the adoption accelerator | Accepted | 2026-07-29 | Jean | [ADR 0007](decisions/0007-deployment-flavors.md) |
| 0008 | Both **white-box** (MAS instrumented with OXP via an OpenTelemetry-based SDK) and **black-box** (proxy propagates traces via eBPF or Envoy filters) operating models are supported | Accepted | 2026-07-29 | Jean | [ADR 0008](decisions/0008-white-box-and-black-box-operating-models.md) |

### Amended in place

ADRs 0001 and 0002 were **rewritten in place** on 2026-07-29 rather than superseded by new files.
Their previous form asserted that "the L7 Envoy filter is the sole allow/block decision point" and
that "eBPF and Wasm are correlation-only" — both contradicted by the GATS instantiation
architecture, which has the proxy amending and injecting, and eBPF/Envoy carrying black-box trace
propagation into OXP. The numbering is stable so existing references still resolve.

## Pending

Open decisions, from [`discussions.md`](discussions.md). Each becomes an ADR when settled.

| Topic | What must be decided | Owner | Beads ID |
|---|---|---|---|
| **Enforcing CF API contract shape** | Submitted-item and `Disposition` message shapes; patch vs replacement for `modify`; attribution for `inject`; synchronous vs async; fail-open vs fail-closed default | Jean | `-2my` |
| **May the proxy decide locally?** | Whether a local fast-path rule is allowed alongside CE dispositions, or the proxy applies only (disagreement D2 in [`issues.md`](issues.md)) | Jean | `-2my` |
| **Cognition Engine guardrail prioritization** | Which guardrail CE the proxy serves first, and whether accelerator CEs are mediated too | Jean | `-pon` |
| **Consuming fabric collective context** | How the proxy reads the fabric's graphs, memories, and beliefs; read vs write; whether the Cognition Store is part of OXP | Jean | `-ezb` |
| **Real-time detection of cognitive challenges** | Which challenges the proxy detects itself versus forwards for a CE to detect | Jean | `-7zk` |
| **Cross-vendor enforcement & trust boundaries** | Mediation across org boundaries and non-bypassability in gray-box MAS | Corentin | `-4fo` |
| **Cilium: mediate or observe only?** | Whether the Cilium flavor applies dispositions or only propagates traces (disagreement D3) | Corentin | Cilium flavor epic |
| **Validation environments** | Mycelium playground vs MAS-Lab as the reference MAS | Rafa | `-40p` |
| **Integration use cases / demos** | Which end-to-end demos prove the charter KPIs | Jean | `-are` |
| **Charter KPI targets & OXP/OXB naming** | Area-lead confirmation of target values, notably the latency budget | Jean | `-j5d` |

## How this log is maintained

**Adding a decision.** Write the ADR as `decisions/NNNN-title.md` with the four sections
(`Status`, `Context`, `Decision`, `Consequences`), add a row to **Decided** here and to the index
in [`decisions/README.md`](decisions/README.md), move the row out of **Pending** and out of
`discussions.md`'s open table, then close the Beads issue.

**Changing a decision.** Prefer a new ADR that references the one it supersedes. Rewrite in place
only when the old text is simply wrong rather than superseded, and record the amendment under
*Amended in place* above.

**Ordering.** Decided is ordered by ADR number, which is chronological. Pending is ordered by
consequence — the Enforcing CF API contract first, because four data paths depend on it.
