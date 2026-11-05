# Beads

The `.beads/issues.jsonl` snapshot committed on `main` is the shared task state.
Local Dolt is a disposable working copy used by `bd`; it is not a separate backlog.
Use `python3 scripts/beads/main_sync.py sync` and follow
[synchronization and guarded export](../docs/README.md#beads-synchronization) before
reading or changing task state. Auto-export is disabled. Do not use `bd dolt pull/push`.

Use `bd list`, `bd show <id>`, `bd update <id> --claim` and `bd close <id>` after
synchronization. Export intentional updates, regenerate documentation and publish through
an authorized Git commit/PR. Main then carries code, docs and task state together.

## Automatic GitHub publication

A push or merge to `main` that changes `.beads/issues.jsonl` runs
`.github/workflows/beads-github-sync.yml`. The workflow reads the export in that
commit and automatically updates the title, description and state of linked
GitHub issues. Dolt remains the work database; CI does not bootstrap a second
Dolt database or write to `refs/dolt/data` for publication.

Use `bd` to change work state, safely export it, and include the export in the
commit. An unlinked Bead stays internal unless it has `publish:github`; that label
opts it into automatic issue creation on main. Created issue bodies contain a
stable Beads ID marker, so retries reuse the same issue even before its URL is
recorded in `external_ref`. Existing links remain supported. Keep the marker when
editing a managed issue; human comments are preserved.

`publish:github` also authorizes automatic reopening of active work. Without
that label, historical/manual closures remain closed, except when the issue
records a closure previously published by this tool and the Bead is now active.
Issue metadata records the last published Bead state. Publication compares the
current committed fields with GitHub directly, so queued/skipped main runs do
not lose pending changes. Human comments remain untouched.

Manual dispatch defaults to a read-only plan and can be scoped to specific Bead
IDs. Superseded main commits do not publish. Set the repository Actions variable
`BEADS_GITHUB_SYNC_PAUSED=true` for an emergency read-only pause. The previous
`BEADS_GITHUB_SYNC_ENABLED` variable belongs to the retired Dolt-based workflow;
it does not gate this automatic export-based publisher.

Cross-machine task synchronization follows the snapshot on main. GitHub publication
never imports JSONL into Dolt and does not publish local-only database changes.
