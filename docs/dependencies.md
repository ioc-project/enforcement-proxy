# Dependencies

<!-- kind: source+generated · source of truth: this file for project edges; Beads for roadmap/issue edges -->

What this T3 depends on, what depends on it, and where each relationship stands.

This file owns **project-level** relationships: T3-to-T3, T3-to-Area, T3-to-BHAG, and named
consumer dependencies. Roadmap and feature dependency graphs live in Beads and should be generated
from `.beads/issues.jsonl`; do not duplicate them by hand here.

## Relationship taxonomy

Every edge below uses one of these relations:

| Relation | Meaning |
|---|---|
| `blocks` | A cannot progress until B is done |
| `depends on` | A needs B's output or contract, but can progress in parallel on stubs |
| `supersedes` | A replaces B; B is retired |
| `duplicates` | A and B describe the same work |
| `contradicts` | A and B make incompatible claims; one must give |
| `relates to` | A and B share context but neither gates the other |
| `part of` | A is a component of B (T3 → Area → BHAG) |

## Dependency graph

```mermaid
flowchart LR
  classDef ours fill:#02C8FF,stroke:#333,color:#000
  classDef peer fill:#D6D6D6,stroke:#333,color:#000
  classDef consumer fill:#FF9000,stroke:#333,color:#000

  EP["Enforcement Proxy T3"]:::ours

  L9["L9 T3<br/>message semantics"]:::peer
  CF["CF T3<br/>trace ingestion,<br/>trajectories, decisions"]:::peer
  LAB["MAS-Lab / Mycelium<br/>validation envs"]:::peer

  CASA["CASA CE"]:::consumer
  DET["Detective Investigations<br/>enforcement layer"]:::consumer
  SEC["Security Detections CE"]:::consumer

  AREA["Area: Cognition Fabric for Scaling"]
  BHAG["BHAG: Internet of Cognition"]

  L9 -->|depends on: L9 message schema| EP
  CF -->|depends on: Enforcement contract ioc.ce.v1| EP
  CF -->|depends on: Tracing contract ioc.cf.tracing.v1| EP
  LAB -->|relates to: validation target| EP

  EP -->|blocks: Enforcing tier| CASA
  EP -->|blocks: Enforcing tier| DET
  EP -->|relates to: Analytics tier only| SEC

  EP -->|part of| AREA
  AREA -->|part of| BHAG
```

Read the arrows as *"the tail is needed by / affects the head."* The two `blocks` edges out of the
proxy are the reason this T3 is on the critical path: **CASA and the Detective Investigations
enforcement layer cannot act on a MAS until the proxy is in-path.**

**CF is our only fabric counterparty.** Since
[ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md), both outbound
contracts — Enforcement (`ioc.ce.v1`) and Tracing (`ioc.cf.tracing.v1`) — terminate at CF, so the
former `depends on OXP` edge is retired. **OXP is no longer a dependency of this T3.** It remains a
peer T3 in the Area with no direct interface to us.

## Project-level dependencies

| # | Relation | Owner (their side) | Owner (ours) | Target date | Progress |
|---|---|---|---|---|---|
| P1 | **Enforcement Proxy `depends on` L9** for message and interaction semantics | L9 main protocol & CEs T3 | **Corentin** | Ongoing | **At risk** — L9 schema still evolving; we mediate without owning it, so churn hits our submit contract |
| P2 | **Enforcement Proxy `depends on` CF** for **trace ingestion** — the Tracing contract `ioc.cf.tracing.v1` ([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)) | CF T3 | Jean | Oct 2026 | **Not started** — contract not yet written (`-3dz.2`), and it gates black-box propagation (`-9xf.1`). Replaces the retired OXP edge |
| P4 | **CASA `blocks on` Enforcement Proxy** — needs the Enforcing tier to act rather than report | CASA CE T3 | Jean | Dec 2026 | **Not started** — target: CASA exercising block/modify/inject in the Dec prototype |
| P5 | **Detective Investigations `blocks on` Enforcement Proxy** — its enforcement layer is defined against the Enforcing CF APIs | Detective Active Investigations CE T3 | Jean | Dec 2026 | **Not started** |
| P6 | **Security Detections `relates to` Enforcement Proxy** — consumes the Analytics tier only, so it is not gated on us; our trace propagation improves its input | Security Detections CE T3 | Rafael | — | **Not started** |
| P7 | **Enforcement Proxy `relates to` MAS-Lab and Mycelium** as validation environments | MAS-Lab T3 / Mycelium T3 | Jean | — | **Open** — target environment undecided (`-40p`) |
| P8 | **Enforcement Proxy `part of` Cognition Fabric for Scaling**, which is `part of` the IoC BHAG | Area Context Leads | Jean | — | **Done** — positioning settled in [ADR 0005](decisions/0005-enforcement-node-of-the-ioc-cognition-fabric.md) |

*Owner (ours)* is the person who carries the relationship, not just the code —
see [`team-assignments.md`](team-assignments.md). The header previously declared a `Dependency`
column that no row filled; it is replaced by `Owner (ours)`.

## Retired dependencies

| # | Former dependency | Retired | Why |
|---|---|---|---|
| P2 *(old)* | **Enforcement Proxy `depends on` OXP** for trace ingest and trajectory reconstruction | 2026-07-29 | `supersedes` — [ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md) moved trace ingestion to the CF Tracing contract (`ioc.cf.tracing.v1`). CF now owns ingestion *and* trajectory reconstruction, so this T3 has no direct OXP interface. Replaced by the current P2. |
| P3 *(old)* | **Enforcement Proxy `depends on` CF** for the Cognition Store contract (`Publish` / `Retrieve/Notify`) | 2026-07-30 | The proxy has **no fabric read path**: `specs/architecture.pptx` puts `Publish` / `Retrieve-Notify` on the **Cognition Engines**, and gives the proxy only its two outbound contracts. We never dial the Store, so there is no contract for us to negotiate. Closed `-ezb`. |

OXP is still a **peer T3 in the Area** — see
[`team-assignments.md`](team-assignments.md) — just not a dependency. Anything we once expected to
negotiate with OXP is now negotiated with CF.

Retiring P3 removes the proxy's last inbound edge. **The only things that flow toward us are the
`Disposition` and the `IngestAck`** — both replies on contracts we initiate.

## Roadmap and Feature Dependencies

Issue-to-issue edges live in Beads and are the authoritative source:

```bash
bd ready                 # issues with no unmet blockers — the live build order
bd show <id>             # one issue's dependencies and dependents
bd list --status=open    # everything open, including the epics
```

`.beads/issues.jsonl` carries the same graph for consumers without the CLI: each row's
`dependencies` array gives `depends_on_id` plus a `type` of `blocks`, `parent-child`, `related`,
or `supersedes`.

Generate roadmap-level dependency views from open epics and their `blocks` / `supersedes`
dependencies. Generate feature-level dependency views from task rows. The dependencies to preserve in
prose are the **two contract bottlenecks**: every data path implements the same submit /
`Disposition` contract (`ioc.ce.v1`) *and* the same trace-emit contract (`ioc.cf.tracing.v1`), so
both are fivefold rework if specified late — one per deployment flavor.

## Open Questions

Open questions are generated from Beads discussion rows and summarized in
[`discussions.md`](discussions.md). Dependency-relevant topics today: how white-box OTel spans map
onto `ioc.cf.tracing.v1` (`ioc-scaling-enforcement-proxy-4hf`), the latency budget
(`ioc-scaling-enforcement-proxy-j5d`, `ioc-scaling-enforcement-proxy-bpj`), and the first
Enforcing-tier consumer (`ioc-scaling-enforcement-proxy-pon`).

Two former topics closed on 2026-07-30 against `specs/architecture.pptx`: which CF surface exposes
the Cognition Store (`-ezb`) and where trajectory context enters the enforcement path (`-m5z`).
Neither is ours — CF attaches trajectory context server-side and the CEs read the Store.
