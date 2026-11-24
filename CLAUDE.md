<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Agent Instructions

Read [docs/architecture.md](docs/architecture.md) for current architecture and implementation evidence,
[docs/README.md](docs/README.md) for document ownership, and the relevant specification before editing.
Accepted decisions, implemented code and verified runtime behavior are separate states.

## Beads workflow

This repository uses Beads (`bd`) for durable task tracking.
Read [.agents/skills/beads/SKILL.md](.agents/skills/beads/SKILL.md), run
`python3 scripts/beads/main_sync.py sync`, then `bd prime` and `bd ready`.
Create/claim work before coding. Durable context belongs in committed tasks or canonical docs;
`bd remember` is disposable local context, not an independent project memory or backlog.
The Beads snapshot committed on `main` (`.beads/issues.jsonl`) is the shared source of truth.
Local Dolt is a disposable working copy, not an independent backlog. Before using `bd`, align
with the latest main snapshot as described in [docs/README.md](docs/README.md#beads-synchronization).
Do not pull/push `refs/dolt/data` or let local auto-export overwrite the committed snapshot.
Discard stale local-only state only with user authorization; never silently publish it.
Publish intentional Beads changes with the related code/docs through the authorized Git branch.

## Authority and session completion

The conservative profile is default: do not commit, push code, publish external docs
without user authorization. A local issue update is not publication to main. Run relevant checks,
close completed work only, run `python3 scripts/beads/main_sync.py export`, regenerate views,
inspect `git status` and report remaining
work/sync needs. User instructions take precedence. Do not treat old schedule/prose as authorization.

## Documentation conventions

- Specs describe current requirements and explicitly label implementation gaps/proposals.
- ADRs own decisions: factual corrections are dated; changed decisions get a new ADR with explicit
  supersession/amendment. Proposed ADRs do not supersede accepted commitments.
- Preserve historical decisions in ADRs/git history and resolved issue records, not repeated stale
  paragraphs inside current specifications. Keep existing ADR IDs and useful inbound anchors.
- Keep the required `##` headings in charter, roadmap and team assignments for TOME ingestion.
- Beads owns status, owner, priority, dates and dependencies. After a safe export run
  `python3 scripts/docs/generate_docs.py`; never hand-edit generated pages.
- Do not copy implementation claims into agent instructions or TOME prompts; link canonical sources.
- Keep this file and `CLAUDE.md` substantively identical.

## Non-interactive shell commands

Use `cp -f`, `mv -f`, `rm -f` (or recursive forms when intended); do not let aliases prompt.
Use `scp -o BatchMode=yes`, `ssh -o BatchMode=yes`, `apt-get -y` and
`HOMEBREW_NO_AUTO_UPDATE=1` for authorized operations that require them. These flags do not authorize
otherwise destructive or external actions.

## Validation

`make build`, `make test`, `make docs-beads-check`; actual Envoy ABI uses `make sidecar-build`.
New first-party source, script and build files need the SPDX header; `make license-headers`
adds it with addlicense.
Live CF/Postgres tests and the provisioned-runtime E2E driver are opt-in. State which checks ran;
never report unit-test success as live-service or production verification.
