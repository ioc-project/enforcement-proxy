# Beads - AI-Native Issue Tracking

Welcome to Beads! This repository uses **Beads** for issue tracking - a modern, AI-native tool designed to live directly in your codebase alongside your code.

## What is Beads?

Beads is issue tracking that lives in your repo, making it perfect for AI coding agents and developers who want their issues close to their code. No web UI required - everything works through the CLI and integrates seamlessly with git.

**Learn more:** [github.com/steveyegge/beads](https://github.com/steveyegge/beads)

## Quick Start

### Essential Commands

```bash
# Create new issues
bd create "Add user authentication"

# View all issues
bd list

# View issue details
bd show <issue-id>

# Update issue status
bd update <issue-id> --claim
bd update <issue-id> --status done

# Sync with Dolt remote
bd dolt push
```

### Working with Issues

Issues in Beads are:
- **Git-native**: Stored in Dolt database with version control and branching
- **AI-friendly**: CLI-first design works perfectly with AI coding agents
- **Branch-aware**: Issues can follow your branch workflow
- **Sync-ready**: Uses Dolt remotes for backup and team sharing

## Why Beads?

✨ **AI-Native Design**
- Built specifically for AI-assisted development workflows
- CLI-first interface works seamlessly with AI coding agents
- No context switching to web UIs

🚀 **Developer Focused**
- Issues live in your repo, right next to your code
- Works offline, syncs when you push
- Fast, lightweight, and stays out of your way

🔧 **Git Integration**
- Dolt-native sync via bd dolt push / bd dolt pull
- Branch-aware issue tracking
- Dolt-native three-way merge resolution

## Get Started with Beads

Try Beads in your own projects:

```bash
# Install Beads
curl -sSL https://raw.githubusercontent.com/steveyegge/beads/main/scripts/install.sh | bash

# Initialize in your repo
bd init

# Create your first issue
bd create "Try out Beads"
```

## Learn More

- **Documentation**: [github.com/steveyegge/beads/docs](https://github.com/steveyegge/beads/tree/main/docs)
- **Quick Start Guide**: Run `bd quickstart`
- **Examples**: [github.com/steveyegge/beads/examples](https://github.com/steveyegge/beads/tree/main/examples)

---

*Beads: Issue tracking that moves at the speed of thought* ⚡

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

Cross-machine Beads database synchronization remains `bd dolt pull/push` and
requires its own authorization. It is independent of publishing the committed
export to GitHub; publication never imports JSONL into Dolt.
