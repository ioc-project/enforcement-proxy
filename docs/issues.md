# Issues & Risk Log

<!-- kind: generated · source of truth: Beads (.beads/issues.jsonl) -->

This page is a generated view over Beads. Do not maintain open risks, issues, or disagreements by
hand here; record them in Beads with labels, then regenerate this view and the TOME wiki pages.

## Source Records

Use `.beads/issues.jsonl` as the GitHub-readable export of Beads. Include rows that are issue-log
material:

- labels containing `risk`
- labels containing `disagreement`
- `issue_type: decision`
- descriptions or notes with migrated markers such as `RISK (was docs/issues.md ...)` or
  `Was D... in the retired docs/issues.md`

Do not include every task or epic. Roadmap epics belong in [`roadmap.md`](roadmap.md); include an
epic here only when it carries explicit risk / disagreement labels or context.

## Generation Rules

- Beads `status: open` belongs in **Open** or **Disagreements**.
- Beads `status: closed` belongs in **Resolved**, using `close_reason` as the resolution summary.
- Label `risk` maps to type `Risk`.
- Label `disagreement` or `issue_type: decision` maps to type `Disagreement`.
- Labels `severity:high`, `severity:medium`, and `severity:low` are authoritative for severity.
  Fall back to priority (`1` high, `2` medium, `3` low) only when no severity label exists.
- Owner, due date, dependencies, successor, and closure state come from Beads.

Suggested page shape:

```markdown
## Open
| Issue / risk | Type | Severity | Why it matters | Mitigation / next step | Owner | Beads ID |

## Disagreements
| Disagreement | Positions | State | Owner | Beads ID |

## Resolved
| Issue | Resolution | Beads ID |
```

## Wiki Generation

Create one `issues/<short-beads-id>.md` page per selected Beads row. Frontmatter fields:
`type: issue`, `kind: dynamic`, `title`, `status`, `beads_id`, `issue_kind`, `severity`, `owner`,
`priority`, `labels`, `due_at` when present, and `superseded_by` when a `supersedes` dependency
exists.

Use body sections `What Is At Stake`, `Mitigation / Next Step`, and `Evidence`.

## How to Work These

```bash
bd list --status=open
bd show <id>
bd create --title="RISK: short name" --description="Why this matters and what to do next" --type=task --priority=2
```

Add or update the Beads issue first. This file is the generated view, not the durable record.
