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
  CF["CF T3<br/>Cognition Store"]:::peer
  OXP["OXP T3<br/>traces, trajectories"]:::peer
  LAB["MAS-Lab / Mycelium<br/>validation envs"]:::peer

  CASA["CASA CE"]:::consumer
  DET["Detective Investigations<br/>enforcement layer"]:::consumer
  SEC["Security Detections CE"]:::consumer

  AREA["Area: Cognition Fabric for Scaling"]
  BHAG["BHAG: Internet of Cognition"]

  L9 -->|depends on: L9 message schema| EP
  CF -->|depends on: Cognition Store contract| EP
  OXP -->|depends on: trace ingest + trajectory API| EP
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

## Project-level dependencies

| # | Relation | Dependency | Owner (their side) | Target date | Progress |
|---|---|---|---|---|---|
| P1 | **Enforcement Proxy `depends on` L9** for message and interaction semantics | L9 main protocol & CEs T3 | Ongoing | **At risk** — L9 schema still evolving; we mediate without owning it, so churn hits our submit contract |
| P2 | **Enforcement Proxy `depends on` OXP** for trace ingest and trajectory reconstruction | OXP (integration & enrichment) T3 | Oct 2026 | **Not started** — interface not yet agreed; blocks the enrichment half of the submit path |
| P3 | **Enforcement Proxy `depends on` CF** for the Cognition Store contract (`Publish` / `Retrieve/Notify`) | CF T3 | Nov 2026 | **Not started** — also unresolved whether the Store is part of OXP (see `-ezb`) |
| P4 | **CASA `blocks on` Enforcement Proxy** — needs the Enforcing tier to act rather than report | CASA CE T3 | Dec 2026 | **Not started** — target: CASA exercising block/modify/inject in the Dec prototype |
| P5 | **Detective Investigations `blocks on` Enforcement Proxy** — its enforcement layer is defined against the Enforcing CF APIs | Detective Active Investigations CE T3 | Dec 2026 | **Not started** |
| P6 | **Security Detections `relates to` Enforcement Proxy** — consumes the Analytics tier only, so it is not gated on us; our trace propagation improves its input | Security Detections CE T3 | — | **Not started** |
| P7 | **Enforcement Proxy `relates to` MAS-Lab and Mycelium** as validation environments | MAS-Lab T3 / Mycelium T3 | — | **Open** — target environment undecided (`-40p`) |
| P8 | **Enforcement Proxy `part of` Cognition Fabric for Scaling**, which is `part of` the IoC BHAG | Area Context Leads | — | **Done** — positioning settled in [ADR 0005](decisions/0005-enforcement-node-of-the-ioc-cognition-fabric.md) |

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
dependencies. Generate feature-level dependency views from task rows. The one dependency to
preserve in prose is the Enforcing CF API contract bottleneck: every data path implements the same
submit / `Disposition` contract.

## Open Questions

Open questions are generated from Beads discussion rows and summarized in
[`discussions.md`](discussions.md). Dependency-relevant topics today include Cognition Store
ownership (`ioc-scaling-enforcement-proxy-ezb`), the latency budget
(`ioc-scaling-enforcement-proxy-j5d`), and the first Enforcing-tier consumer
(`ioc-scaling-enforcement-proxy-pon`).
