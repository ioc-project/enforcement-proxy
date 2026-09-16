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

## Checkout setup and CI

After installing Beads, run `scripts/install-beads-hooks.sh` once per checkout. It first verifies
that local Dolt and the tracked export agree, then configures the versioned `.beads-hooks/`
directory so commits, merges, checkouts, and pushes run the Beads hook chain. If it refuses, recover
the local database from `refs/dolt/data` (a fresh clone is safest) before enabling hooks.

The **Docs and Beads consistency** GitHub Action validates JSONL shape and unique IDs, generated
document markers, Markdown links and anchors, and the TOME heading contracts in the charter,
roadmap, and team assignments. It runs on pull requests and `main` whenever those inputs change.

## Required templates

| Document | Category | What it is |
|----------|----------|------------|
| [`charter.md`](charter.md) | stable | The problem, why now, alignment, scope, ICP, goals, and KPIs. **The highest-value document here.** |
| [`roadmap.md`](roadmap.md) | generated | Epic-only roadmap snapshot generated from Beads, targeting 2026-12-15 delivery. |
| [`architecture.md`](architecture.md) | source | The architecture of record: the three bands, the **two outbound contracts to CF**, the `Disposition` loop, how the proxy gets in path, white-box vs black-box, and evidence. |
| [`discussions.md`](discussions.md) | generated | How to render open questions from Beads `discussion` / `open-question` rows. |
| [`team-assignments.md`](team-assignments.md) | stable | Roster, leadership and decision responsibility, advisors, partner engagement owners. |
| [`dependencies.md`](dependencies.md) | source + generated | Project-level dependency edges live here; roadmap/issue dependency views come from Beads. |
| [`issues.md`](issues.md) | generated | How to render issues, risks, and **disagreements** from Beads labels. |
| [`status.md`](status.md) | generated | How to render current health, risks, open decisions, and ready work from Beads. |
| [`actions.md`](actions.md) | generated | Clean next-task snapshot from Beads, aligned with the roadmap. |
| [`decision-log.md`](decision-log.md) | generated | How to render every decision, pending and decided, from ADRs plus Beads discussions. |

## Supporting documents

| Document | What it is |
|----------|------------|
| [`glossary.md`](glossary.md) | Source definitions, one `##` heading per term. **Start here if a term is unfamiliar.** |
| [`decisions/`](decisions/README.md) | Numbered ADRs, **and the hand-maintained index of them** — the authoritative decision record. `decision-log.md` is a generated view over this plus Beads. |
| [`specs/`](specs/README.md) | Behavioural specs: mediated paths, the disposition loop, the audit record, the API tiers, and the two CF contracts — Enforcement (`ioc.cf.enforcement.v1`) and Tracing (`ioc.cf.tracing.v1`). |
| [`demos/`](demos/README.md) | Demonstration scenarios — what is shown on the day, in what order, and the coverage boundary that must be narrated alongside it. A scenario's shape is settled in an ADR; these hold the form it takes. |

## Related sources of truth

- [`../.tome/wiki.md`](../.tome/wiki.md) — ingest steering for the TOME agent: which file feeds which
  wiki page, and how to reconstruct the roadmap from `.beads/issues.jsonl`.
- [`../README.md`](../README.md) — concise project overview and current maturity.
- Component READMEs under [`../backend/`](../backend/README.md),
  [`../frontend/`](../frontend/README.md), [`../wasm/`](../wasm/README.md),
  [`../sdk/`](../sdk/README.md), [`../deployments/`](../deployments/README.md),
  [`../scripts/`](../scripts/README.md) — `backend/` carries an implemented HTTP sidecar path: the
  Envoy Go filter mediates explicitly configured HTTP routes, asks CF for a reference-only
  disposition, applies `allow` / `block`, and records audit evidence through the controller BFF.
  The Rust data plane, AgentBridge/SLIM, supervisor, Cilium, SDK, injection, and tracing remain
  future work; they are not implied by the implemented HTTP path.
- Beads (`bd`) — active work and the roadmap. The local Dolt DB is the source of truth;
  `.beads/issues.jsonl` is a passive export.

## Conventions

- **Generated views are not records.** Update Beads or ADR files, then regenerate the view.
- **Beads is authoritative for work state.** Markdown carries narrative and commitments; `bd ready`
  and `bd show <id>` carry current state.
- **A settled discussion becomes an ADR.** Write `decisions/NNNN-title.md`, then close the Beads
  issue with the ADR or successor in `close_reason`.
- **Actions are generated from Beads.** [`actions.md`](actions.md) is a compact next-task view, not a
  second tracker. Update Beads first, then regenerate the page.
