# Discussions

<!-- kind: generated · source of truth: Beads (.beads/issues.jsonl) + ADRs when settled -->

This page is a generated view of topics that are open, under discussion, and not yet decided. Do
not maintain topic tables by hand here; record the topic in Beads, then regenerate this file and
the pending-decision wiki pages.

Decided direction lives in numbered ADRs under [`decisions/`](decisions/README.md). The combined
pending-and-decided index is [`decision-log.md`](decision-log.md).

## Source Records

Use `.beads/issues.jsonl` as the GitHub-readable export of Beads. Include:

- rows with label `discussion`
- rows with label `open-question`
- open `issue_type: decision` rows with label `disagreement`
- open epics with an explicit `OPEN:` paragraph when the question is also referenced by this
  project documentation; the current example is the Cilium flavor scope question

## Generation Rules

- Open selected rows belong in **Open topics**.
- Closed selected rows belong in **Resolved into decisions**.
- Strip prefixes like `[Discussion]` and `UNDER DISCUSSION`, but keep the unresolved question,
  options, owner, and why it matters.
- Use `close_reason` for settled direction.
- If a `supersedes` dependency exists, name the successor Beads issue or epic.
- If `close_reason` names an ADR, link that ADR as the decision record.
- Beads is authoritative for status, labels, owner, priority, dependencies, and closure.

Suggested page shape:

```markdown
## Open Topics
| Topic | What is open | Owner | Beads ID |

## Resolved Into Decisions
| Former topic | Resolved as | Successor |
```

## Wiki Generation

Open topics become proposed decision pages under `decisions/<slug>.md`. Use a stable slug from the
Beads ID unless an ADR already exists for the topic. Frontmatter fields: `type: decision`,
`kind: dynamic`, `status: proposed`, `title`, `owner`, `beads_id`, `labels`, and `due_at` when
present.

## How to Work These

```bash
bd list --label=discussion
bd show <id>
bd create --title="[Discussion] short topic" --description="What is open and why it matters" --type=task --priority=3 --label=discussion
```

When a topic settles, write the ADR in [`decisions/`](decisions/README.md), close the Beads issue
with the ADR or successor in `close_reason`, and add a `supersedes` dependency if remaining
implementation work moved to an epic.
