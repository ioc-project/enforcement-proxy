# Decision Log

<!-- kind: generated · source of truth: docs/decisions/ + Beads (.beads/issues.jsonl) -->

This page is a generated index over project decisions. Do not duplicate the ADR index or pending
discussion table by hand here.

## Source Records

- **Decided** decisions are the numbered ADR files in [`decisions/`](decisions/README.md). Each ADR
  is the full record and carries `Status`, `Context`, `Decision`, and `Consequences`.
- **Pending** decisions are selected from `.beads/issues.jsonl` using the
  [`discussions.md`](discussions.md) generation rules.

## Generation Rules

- Build **Decided** by listing `docs/decisions/NNNN-*.md` in numeric order.
- Derive the decision title from the ADR H1.
- Derive status from the ADR `Status` section.
- Preserve known amendments from ADR text; ADRs 0001 and 0002 were rewritten in place on
  2026-07-29, so existing references stay stable.
- Build **Pending** from open Beads discussion / open-question / disagreement rows.
- Do not create a pending row for a topic that already has an accepted ADR.

Suggested page shape:

```markdown
## Decided
| # | Decision | Status | Record |

## Pending
| Topic | What must be decided | Owner | Beads ID |
```

## Maintenance

Adding a decision means writing a new ADR under [`decisions/`](decisions/README.md) and closing the
corresponding Beads discussion. Changing a decision should normally be a new ADR that references
the one it supersedes; rewrite in place only when the old text is simply wrong rather than
superseded.
