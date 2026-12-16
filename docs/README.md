# IoC Enforcement Proxy documentation

Start with [architecture](architecture.md) for current components and evidence, then
[charter](charter.md) for commitments and [specifications](specs/README.md) for behavior.

The supported adapters are **Envoy and OpenShell**, including AgentBridge applications on
OpenShell. [ADR 0051](decisions/0051-retire-shadi-flavor-for-oss.md) retires SHADi and its
native MCP/SLIM integration from OSS; it is not an upcoming or experimental install option.
Removed `shadi` selections fail explicitly without fallback.

[ADR 0050](decisions/0050-retire-envoy-boundary-activity-publication.md) separately
retires Envoy boundary activity publication. Envoy uses existing activity references;
application telemetry and configured Istio correlation do not restore a proxy publisher.

The [setup CLI documentation](../cli/README.md) is maintained with the Python package
under `cli/`; its generic MAS guides and parser reference are built locally with
`make cli-docs`. The [Python onboarding guide](../portal/docs/quickstart/python.md)
covers cooperative Envoy clients, framework integrations and one version 2
file per runtime. The [OpenShell v2 guide](../cli/README.md#openshell-with-one-yaml)
covers native services and Deployments. For the v1 installer, install
[ioc-proxy-cli from PyPI](https://pypi.org/project/ioc-proxy-cli/).
The [CLI publication guide](../.github/actions/ci/README.md)
describes automatic versioning and Trusted Publishing.

The maintained [compatibility guide](../cli/README.md#check-application-compatibility)
owns the read-only onboarding workflow, snapshot inputs and diagnostic statuses.
The [demo application guide](../demos/applications/README.md) owns shared
Docker/Minikube sources, tests and generated Helm wrapper assets.

## Project naming

The public project name is **IoC Enforcement Proxy**. Use it in titles, introductory
prose and published documentation. The repository is
[`ioc-project/enforcement-proxy`](https://github.com/ioc-project/enforcement-proxy).
The setup package and command are `ioc-proxy-cli`, with Python module `ioc_proxy_cli`.
Published proxy images use `ghcr.io/ioc-project/ioc-<component>`; the
[image catalogue and migration guide](../deployments/images.md) owns their names.
Existing Go module paths, Helm identifiers and Beads IDs remain technical interfaces;
their historical prefixes are not the public project title. Versioned source links
and ADR history retain their provenance.

## Ownership and sources of truth

| Document | Category | Owns |
|---|---|---|
| [charter](charter.md) | Stable | Purpose, delivery commitments, KPI definitions |
| [architecture](architecture.md) | Source | Current design, component inventory, coverage, implementation evidence |
| [specs](specs/README.md) | Source | Behavior, shipped wire fields, implementation gaps and proposals |
| [ADRs](decisions/README.md) | Records + generated index | Decisions and their lifecycle; index is generated |
| [dependencies](dependencies.md) | Source | Cross-project relationships; task dependencies stay in Beads |
| [team assignments](team-assignments.md) | Stable | Roster and decision responsibility |
| [glossary](glossary.md) | Source | Project terminology |
| [demos](demos/README.md) | Source | Scenario, profiles and acceptance evidence |
| [roadmap](roadmap.md), [status](status.md), [actions](actions.md) | Generated | Dated Beads snapshots |
| [issues](issues.md), [discussions](discussions.md), [decision log](decision-log.md) | Generated | Risks, pending topics and ADR status |

The Beads snapshot committed on `main` owns shared work state. Local Dolt is a disposable working
copy of that snapshot. Specs own requirements; code and named
runs establish implementation/verification. A conflict between them is an explicit implementation
gap, not permission to silently weaken a requirement. Accepted ADRs may be unimplemented;
Proposed ADRs do not supersede accepted decisions. CF owns its published schema.

## History and ADR maintenance

Keep ADR IDs and historical rationale. Correct factual errors with dated notes; write a new ADR
for a changed decision and link the exact scope of amendment/supersession. Current specs should
read as current contracts, with links to history rather than accumulated strike-through paragraphs.
ADR 0051 preserves historical SHADi/SLIM rationale and links pinned pre-retirement specs;
those sources do not override current support. CF-owned published schemas and stored audit
history remain unchanged, with compatibility and any later cleanup owned by CF.

## Generation and checks

After synchronizing and making intentional task changes with `bd`, run:

```sh
python3 scripts/beads/main_sync.py export
python3 scripts/docs/generate_docs.py
make docs-beads-check
```

The export command fetches main and compares complete records against the synchronization
baseline. It refuses a changed main, manual edits to the snapshot, or missing main IDs.
Review the resulting diff before an authorized commit/push.

`generate_docs.py --check` compares deterministic output without writing. The consistency checker
validates export IDs, generated views and local Markdown links/anchors, including
the CLI README and demo/test guides. The CLI site's source pages link to generated
pages absent from clean checkouts; `make cli-docs` validates that complete site in
strict mode after generation. Generated build output and bundled upstream
deployment assets are outside the source-document scan. The checker does not
require a mirrored agent-instruction file or prescribed section headings, and cannot
prove architectural truth or live runtime behavior.
The generated timestamp is derived from the exported records, not the machine clock.

## Beads synchronization

As selected by Rafael on 2026-11-04, `.beads/issues.jsonl` on `main` is authoritative.
The independent `refs/dolt/data` workflow is retired for this repository. Do not run
`bd dolt pull/push`; local database history and memories cannot override main.
Keep `export.auto` disabled so reads or task edits cannot silently replace the tracked snapshot.

Use the single command from the primary checkout:

```sh
python3 scripts/beads/main_sync.py sync
python3 scripts/beads/main_sync.py check
```

Both fetch `origin/main` by default. `--offline` explicitly uses the last fetched ref.
The checkout's snapshot must match main before `sync`; update Git with a fast-forward or
normal integration first. The tool does not overwrite tracked file edits or update your branch.
A verified local baseline distinguishes an unchanged older database from pending task changes.
Pending changes stop synchronization. Export/review them, or use `sync --discard-local` only
when their removal is intended; that option never discards edits to the tracked snapshot.

On a new clone, `sync` bootstraps from the committed snapshot in a temporary Git repository
without a remote, verifies all fields and relationships, then installs the embedded database.
It does not adopt or modify the old `refs/dolt/data`. Rebuilding removes obsolete local IDs,
labels and dependencies, unlike incremental import. Before replacement, the old database and
export are backed up under `.beads/main-sync-backups/`. A failed build keeps the old database.
Beads 1.1.2 with its embedded backend is qualified; redirected/linked worktrees and server-mode
databases are refused rather than resetting a shared store. Run Beads operations in the primary
checkout. Do not run other `bd` writers concurrently with synchronization.

Install the versioned Git hooks once per clone:

```sh
sh scripts/beads/install-beads-hooks.sh
```

The installer verifies an existing export or synchronizes a fresh copy first.
Post-merge/branch-checkout hooks synchronize a clean local
copy using the fetched ref; with pending changes they warn and retain the work. Pre-commit
checks the staged snapshot; pre-push fetches main and checks the committed snapshot. These
hooks require `bd` and Python and are local safeguards, not a replacement for CI or review.
A new clone needs the installer: Git does not automatically enable versioned hooks.

Use `bd` for task updates, then guarded export and documentation generation. The local baseline
and backups are ignored by Git. Local-only memories are disposable; durable project context
belongs in reviewed task records or canonical documentation. Changes become shared work state
when the authorized Git commit reaches main.

## Publication

The [documentation portal](../portal/README.md) is the public entry point. It summarizes
the IoC integration, the Envoy and OpenShell adapters and AgentBridge on OpenShell.
CF owns the [canonical platform/NOA quickstart](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/);
the portal links it to proxy-specific configuration and qualification.
The developer demo guides own workflow-switching instructions.
Detailed deployment and acceptance guides remain in this repository. Build the portal locally with `make portal`; the
`docs-portal` workflow publishes it to GitHub Pages from `main`.

The Confluence publisher reads the same Markdown; offline rendering is available before an
authorized publish. Generated-view checks must pass in publication CI. Editing local sources does
not update already-published Confluence pages, and no external publication is implied by validation.
