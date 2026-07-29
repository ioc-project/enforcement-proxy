# Status

<!-- kind: generated · source of truth: Beads (.beads/issues.jsonl) -->

This page is a generated view over Beads. Do not maintain weekly status by hand here; update Beads,
then regenerate the project status summary from `.beads/issues.jsonl`.

## Source Records

Use `.beads/issues.jsonl` as the GitHub-readable Beads export. Read every row and derive status
from:

- `status`
- `priority`
- `due_at`
- `labels`
- `close_reason`
- `dependencies`
- `updated_at`

## Generation Rules

- **Overall health** comes from open P1/P2 items:
  - `blocked` if any critical-path P1 item is blocked by an unmet dependency past or near its
    target date
  - `at risk` if high-severity risks are open, due dates are close, or the next milestone lacks its
    required prerequisites
  - `on track` only when current P1 work has no unmet blockers and no high-severity open risks
- **Current milestone** is the earliest open P1/P2 item with `due_at`.
- **Recently completed** comes from closed rows ordered by `closed_at` / `updated_at`.
- **At risk** comes from open rows labeled `risk`, especially `severity:high` and
  `severity:medium`.
- **Open decisions / asks** come from rows labeled `discussion`, `open-question`, or
  `disagreement`.
- **Ready next work** comes from open rows with no unmet `blocks` dependencies.

Suggested page shape:

```markdown
## Summary
Health: <on track | at risk | blocked>
Next milestone: <title> (<due date>)

## Recently Completed
| Item | Outcome | Beads ID |

## At Risk
| Risk | Severity | Owner | Beads ID |

## Open Decisions And Asks
| Topic | Owner | Beads ID |

## Ready Next
| Work | Priority | Due | Beads ID |
```

## Notes

The generated status should be short and current. Long-term plan belongs in
[`roadmap.md`](roadmap.md), risks in [`issues.md`](issues.md), decisions in
[`decision-log.md`](decision-log.md), and named human commitments in [`actions.md`](actions.md).
