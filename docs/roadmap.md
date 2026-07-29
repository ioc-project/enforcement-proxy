# Roadmap

<!-- kind: generated · source of truth: Beads (.beads/issues.jsonl) + charter framing -->

This page is a generated narrative over the Beads roadmap. Do not maintain milestone, delivery, or
epic tables by hand here; update Beads, then regenerate this view.

## Intent

This roadmap covers **Aug 2026 -> Dec 2026** (Q1-Q2 FY27) and lands one headline outcome: a
**working prototype and demo of end-to-end enforcement on a Kubernetes MAS on 2026-12-04**, in
which a Cognition Engine blocks, modifies, and injects into a live L9 interaction through the
Enforcing Cognition Fabric APIs.

The local Beads Dolt database is the source of truth. `.beads/issues.jsonl` is the passive export
and the only Beads artifact a GitHub-only consumer can read. Treat Beads as authoritative for
status, priority, due dates, hierarchy, dependencies, supersession, and closure.

## Generation Rules

Read `.beads/issues.jsonl`, one JSON object per line.

- Rows with `issue_type: epic` are roadmap workstreams.
- A dependency with `type: parent-child` groups tasks under epics.
- A dependency with `type: blocks` means `issue_id` is blocked by `depends_on_id`.
- A dependency with `type: supersedes` means `issue_id` was retired in favor of `depends_on_id`;
  use `close_reason` for the narrative.
- `priority` maps to roadmap tier: `1` current / critical path, `2` next, `3` discussion or
  stretch.
- `due_at` is the dated commitment.
- `status` is authoritative for progress.
- Labels may add interpretation: `discussion` marks an open question, `hackathon` marks demo work.

Suggested page shape:

```markdown
## Milestones
| Milestone | Target | Outcome & Success Signal | Owner | Status |

## Delivery Plan
| Deliverable | Workstream | Target Date | Release Type | Supports Milestone | Owner | Status |

## Epics
| Priority | Epic | Role in IoC | Beads ID | Due |

## Progress Summary
## Dependencies & Open Questions
```

## Fixed Framing

- Fiscal year runs **Aug 1 - Jul 31**; early December 2026 is **Q2 FY27**.
- The December 2026 outcome is a **prototype + demo**, not OSS/CSS.
- The critical dependency is the Enforcing CF API contract: one submit / `Disposition` shape is
  implemented by the sidecar + Envoy, eBPF, Cilium, and interceptor SDK paths.
- The strategic argument is that CASA and Detective Investigations cannot enforce on a MAS until
  this proxy is in-path.

## How to Read the Roadmap

```bash
bd ready
bd list --status=open
bd show <id>
bd list --label=discussion
bd stats
```

Without the CLI, derive the roadmap from `.beads/issues.jsonl`. See
[`../.tome/wiki.md`](../.tome/wiki.md) for the TOME ingest procedure.
