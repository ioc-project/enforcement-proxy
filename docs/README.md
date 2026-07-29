# docs/

Project documentation for `ioc-scaling-enforcement-proxy`. **Start with
[`charter.md`](charter.md)**, then [`architecture.md`](architecture.md).

This set follows the org TOME template list. Each file notes its category:

- **stable** — human-owned commitments that change deliberately
- **source** — canonical project explanation or specification
- **generated** — an index/view assembled from Beads or ADR files, not maintained by hand
- **source + generated** — a file that owns one canonical section and delegates live state to a
  generated view

The **active roadmap lives in Beads**. Generated docs explain how to render GitHub-readable views
from `.beads/issues.jsonl`.

## Required templates

| Document | Category | What it is |
|----------|----------|------------|
| [`charter.md`](charter.md) | stable | The problem, why now, alignment, scope, ICP, goals, and KPIs. **The highest-value document here.** |
| [`roadmap.md`](roadmap.md) | generated | How to render milestones, delivery plan, epics, progress, and open questions from Beads. |
| [`architecture.md`](architecture.md) | source | The architecture of record: the three Cognition Fabric API tiers, the `Disposition` loop, the four deployment flavors, and white-box vs black-box. |
| [`discussions.md`](discussions.md) | generated | How to render open questions from Beads `discussion` / `open-question` rows. |
| [`team-assignments.md`](team-assignments.md) | stable | Roster, leadership and decision responsibility, advisors, partner engagement owners. |
| [`dependencies.md`](dependencies.md) | source + generated | Project-level dependency edges live here; roadmap/issue dependency views come from Beads. |
| [`issues.md`](issues.md) | generated | How to render issues, risks, and **disagreements** from Beads labels. |
| [`status.md`](status.md) | generated | How to render current health, risks, open decisions, and ready work from Beads. |
| [`actions.md`](actions.md) | source | Open and closed actions, each with a named owner and a due date. |
| [`decision-log.md`](decision-log.md) | generated | How to render every decision, pending and decided, from ADRs plus Beads discussions. |

## Supporting documents

| Document | What it is |
|----------|------------|
| [`glossary.md`](glossary.md) | Source definitions, one `##` heading per term. **Start here if a term is unfamiliar.** |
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

- **Generated views are not records.** Update Beads or ADR files, then regenerate the view.
- **Beads is authoritative for work state.** Markdown carries narrative and commitments; `bd ready`
  and `bd show <id>` carry current state.
- **A settled discussion becomes an ADR.** Write `decisions/NNNN-title.md`, then close the Beads
  issue with the ADR or successor in `close_reason`.
- **Actions are the exception.** [`actions.md`](actions.md) is a lightweight commitment ledger for
  named human asks; when an action becomes engineering work, move it into Beads and close the action
  row with the Beads ID.
