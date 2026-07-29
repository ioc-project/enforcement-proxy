# docs/

Project documentation for `ioc-scaling-enforcement-proxy`. **Start with
[`charter.md`](charter.md)**, then [`architecture.md`](architecture.md).

This set follows the org TOME template list. Each file notes its category — **stable** (human-owned
beliefs and commitments) or **dynamic** (kept current as work progresses) — and its source of truth.
The **active roadmap lives in Beads**; [`roadmap.md`](roadmap.md) is the dated narrative over it.

## Required templates

| Document | Category | What it is |
|----------|----------|------------|
| [`charter.md`](charter.md) | stable | The problem, why now, alignment, scope, ICP, goals, and KPIs. **The highest-value document here.** |
| [`roadmap.md`](roadmap.md) | dynamic | Milestones and the delivery plan to the **2026-12-04** prototype + demo, plus progress against them. |
| [`architecture.md`](architecture.md) | dynamic | The architecture of record: the three Cognition Fabric API tiers, the `Disposition` loop, the four deployment flavors, and white-box vs black-box. |
| [`discussions.md`](discussions.md) | dynamic | Open questions — not yet decided. Each tracked as a Beads `discussion` issue. |
| [`team-assignments.md`](team-assignments.md) | stable | Roster, leadership and decision responsibility, advisors, partner engagement owners. |
| [`dependencies.md`](dependencies.md) | dynamic | The dependency graph and table — who we depend on, and who is blocked on us. |
| [`issues.md`](issues.md) | dynamic | Issues, risks, and **disagreements**. |
| [`status.md`](status.md) | dynamic | Weekly curated status for async updates. |
| [`actions.md`](actions.md) | dynamic | Open and closed actions, each with a named owner and a due date. |
| [`decision-log.md`](decision-log.md) | dynamic | Every decision, pending and decided — an index over `decisions/` and `discussions.md`. |

## Supporting documents

| Document | What it is |
|----------|------------|
| [`glossary.md`](glossary.md) | Definitions, one `##` heading per term. **Start here if a term is unfamiliar.** |
| [`decisions/`](decisions/README.md) | Numbered ADRs — the full record behind each decided item in `decision-log.md`. |
| [`specs/`](specs/README.md) | Behavioural specs: mediated paths, the disposition loop, the audit record, the API tiers. |
| [`hackathon.md`](hackathon.md) | The two hackathon entries built on this proxy, and how they feed the real epics. |

## Related sources of truth

- [`../.tome/wiki.md`](../.tome/wiki.md) — ingest steering for the TOME agent: which file feeds which
  wiki page, and how to reconstruct the roadmap from `.beads/issues.jsonl`.
- [`../README.md`](../README.md) — concise project overview and current maturity.
- Component READMEs under [`../backend/`](../backend/README.md),
  [`../frontend/`](../frontend/README.md), [`../wasm/`](../wasm/README.md),
  [`../sdk/`](../sdk/README.md), [`../deployments/`](../deployments/README.md),
  [`../scripts/`](../scripts/README.md) — **intended** contents; all structure-only today.
- Beads (`bd`) — active work and the roadmap. The local Dolt DB is the source of truth;
  `.beads/issues.jsonl` is a passive export.

## Conventions

- **Retire, don't delete.** Move rows to a *Resolved* / *Closed* section so the record survives.
- **Beads is authoritative for status.** Markdown carries narrative and commitments; `bd ready` and
  `bd show <id>` carry current state.
- **A settled discussion becomes an ADR.** Write `decisions/NNNN-title.md`, index it in
  [`decision-log.md`](decision-log.md) and [`decisions/README.md`](decisions/README.md), move the row
  out of [`discussions.md`](discussions.md), and close the Beads issue.
