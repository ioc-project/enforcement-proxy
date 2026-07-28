# docs/

Project documentation for `ioc-scaling-enforcement-proxy`. Start here.

This set stays high-level. Deep design and byte-level contracts are added as the
implementation lands. The **active roadmap lives in Beads**, not in Markdown — see
[`roadmap.md`](roadmap.md).

## Contents

| Document | What it is |
|----------|------------|
| [`charter.md`](charter.md) | Mission, scope, non-goals, and maturity of the project. |
| [`team.md`](team.md) | Who is on the team and their roles. |
| [`roadmap.md`](roadmap.md) | How the Beads-backed roadmap works and the current epics. |
| [`glossary.md`](glossary.md) | Definitions of the main terms (IoC, L9, OXP, Cognition Fabric, CE, Envoy/L7, traceparent, proxy vocabulary). |
| [`decisions/`](decisions/README.md) | Tracked decisions (ADRs) — the "why". Includes [open questions](decisions/open-questions.md) still under discussion. |
| [`specs/`](specs/README.md) | Specifications for the initial behavior (traffic paths, request log, enforcement rules, CE contract). |

## Related sources of truth

- [`../.tome/wiki.md`](../.tome/wiki.md) — product scope + navigation guide for the ingesting agent.
- [`../README.md`](../README.md) — concise project overview and maturity.
- Component READMEs under [`../backend/`](../backend/README.md), [`../frontend/`](../frontend/README.md),
  [`../wasm/`](../wasm/README.md), [`../sdk/`](../sdk/README.md),
  [`../deployments/`](../deployments/README.md), [`../scripts/`](../scripts/README.md).
- Beads (`bd`) — active work and decisions; the local Dolt DB is the source of truth.
