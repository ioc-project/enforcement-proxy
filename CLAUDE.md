# Project Instructions for AI Agents

This file provides instructions and context for AI coding agents working on this project.

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:6cd5cc61 -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for persistent knowledge — do NOT use MEMORY.md files

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/SYNC_CONCEPTS.md for details and anti-patterns.

## Agent Context Profiles

The managed Beads block is task-tracking guidance, not permission to override repository, user, or orchestrator instructions.

- **Conservative (default)**: Use `bd` for task tracking. Do not run git commits, git pushes, or Dolt remote sync unless explicitly asked. At handoff, report changed files, validation, and suggested next commands.
- **Minimal**: Keep tool instruction files as pointers to `bd prime`; use the same conservative git policy unless active instructions say otherwise.
- **Team-maintainer**: Only when the repository explicitly opts in, agents may close beads, run quality gates, commit, and push as part of session close. A current "do not commit" or "do not push" instruction still wins.

## Session Completion

This protocol applies when ending a Beads implementation workflow. It is subordinate to explicit user, repository, and orchestrator instructions.

1. **File issues for remaining work** - Create beads for anything that needs follow-up
2. **Run quality gates** (if code changed) - Tests, linters, builds
3. **Update issue status** - Close finished work, update in-progress items
4. **Handle git/sync by active profile**:
   ```bash
   # Conservative/minimal/default: report status and proposed commands; wait for approval.
   git status

   # Team-maintainer opt-in only, unless current instructions forbid it:
   git pull --rebase
   git push
   git status
   ```
5. **Hand off** - Summarize changes, validation, issue status, and any blocked sync/commit/push step

**Critical rules:**
- Explicit user or orchestrator instructions override this Beads block.
- Do not commit or push without clear authority from the active profile or the current user request.
- If a required sync or push is blocked, stop and report the exact command and error.
<!-- END BEADS INTEGRATION -->


## Architecture Overview

The **Enforcement node of the IoC Cognition Fabric**. The proxy **mediates** all in-scope L9
conversations and tool calling in a multi-agent system (MAS), submits each item to the **Enforcing
Cognition Fabric APIs**, and **applies the returned `Disposition`**. `allow` and `block` are the
initial target; `modify` and `inject` are **deferred, not dropped** (ADR 0013). It is mechanism, not
policy: a Cognition Engine decides — and **CF, not the proxy, calls the CEs** (ADR 0015).

The proxy has **two contracts, both with CF, both outbound, and there is no third**: **Enforcement**
(`ioc.cf.enforcement.v1` — submit, wait for a `Disposition`; since ADR 0011 the submit is **reference-only**,
carrying `workspace_id` / `mas_id` / source and destination agent / `trace_id` rather than content,
and the call is proto and blocking) and **Tracing** (`ioc.cf.tracing.v1` — emit
correlated traces into CF ingestion, emit-only, returns an `IngestAck`). Six deployment flavors
implement both — sidecar + Envoy filter (the Kubernetes default), eBPF, Cilium, a container
supervisor running as PID 1 in the agent's container for MAS deployed without Kubernetes, an
in-process interceptor SDK for dev/test, and a **SLIM mediation endpoint** — the only flavor not on
HTTP, which terminates SLIM sessions on both sides and relays, because SLIM's end-to-end MLS
encryption makes every network position payload-blind (ADR 0010). Two operating models: white-box (the MAS is instrumented with an
OpenTelemetry SDK) and black-box (the proxy propagates traces itself via eBPF or Envoy filters). Both
emit to CF ingestion.

Three bands, per `specs/architecture.pptx`: **MAS** (black-box, not owned) → **AI Agent Pod** (the
agent workload plus our sidecar; traffic arrives transparently or by delegation) → **CF** (a peer T3
that owns ingestion, trajectories, and decisions). The proxy is in the pod, **not** inside the fabric.

Read [`docs/charter.md`](docs/charter.md) and [`docs/architecture.md`](docs/architecture.md) first;
[`docs/glossary.md`](docs/glossary.md) for vocabulary; [`.tome/wiki.md`](.tome/wiki.md) for how TOME
ingests this repo. The roadmap lives in Beads — `bd ready` / [`docs/roadmap.md`](docs/roadmap.md).

**Do not reintroduce these retired claims** — every one of them is now false:

- ~~"the L7 Envoy filter is the sole allow/block decision point"~~ → the proxy applies a
  `Disposition`, and the target set also covers `modify` and `inject`; Envoy is a data-path mechanism.
  (ADR 0001, rewritten in place 2026-07-29.) *Note the delivery order: `allow`/`block` first, the other
  two deferred — ADR 0013.*
- ~~"eBPF and Wasm are correlation-only"~~ → they are the black-box trace-propagation path. (ADR
  0002, rewritten in place 2026-07-29.)
- ~~"the proxy sends traces to OXP"~~ → traces are emitted into **CF ingestion** over the Tracing
  contract `ioc.cf.tracing.v1`, and **OXP is not a dependency of this T3**. (ADR 0009 supersedes 0002
  on the destination, 2026-07-29.)
- ~~"the proxy reads trajectories and Cognition Store findings to enrich what it submits"~~ → the
  proxy has **no fabric read path**. CF attaches trajectory context to the submitted item
  server-side, and the **Cognition Engines** — not the proxy — `Publish` / `Retrieve-Notify` on the
  Cognition Store. Two outbound contracts, nothing inbound but the `Disposition` and the `IngestAck`.
  (`specs/architecture.pptx`; ADR 0009 consequences amended 2026-07-30; closed Beads `-m5z`, `-ezb`,
  retired the **old** dependency P3 — the P3 slot now carries the Enforcement-contract dependency.)
- ~~"the three API tiers are the load-bearing idea"~~ → the load-bearing idea is **one in-path node,
  two outbound contracts to CF**. The tier ladder is background: Enforcing is simply the only tier
  needing us. Its canonical table lives in `docs/specs/enforcement-contract.md`. (2026-07-30.)
- ~~"the Enforcement contract is `ioc.ce.v1`"~~ / ~~"its RPC is `Evaluate`"~~ / ~~"`/disposition` is
  just spec vocabulary"~~ → the contract is **`ioc.cf.enforcement.v1`**, service **`Enforcement`**,
  and `/disposition` became the **RPC name `GetDisposition`**. Named for CF because CF is the party
  the proxy calls. (ADR 0014, 2026-08-13; supersedes the naming in 0004, 0005, 0009, 0011.)
- ~~"the proxy dials a Cognition Engine"~~ / ~~"chain orchestration stays proxy-side"~~ → the proxy
  holds **no CE connection, no CE registry, and no CE chain**. It calls one CF endpoint and applies one
  `Disposition`; **CF** selects, invokes, orders and aggregates the CEs. A CE author generates against
  CF's contract, not ours. (ADR 0015, 2026-08-13; supersedes ADR 0004 on orchestration. **CF confirmed
  this on 2026-08-24** — the Cognition Fabric Node owns CE orchestration, sequencing included; 0015 is
  no longer provisional and `-4mm` is closed.)

## Conventions & Patterns

- **Documentation is the deliverable** until implementation starts. `docs/` follows a fixed
  10-template set — see [`docs/README.md`](docs/README.md); don't add ad-hoc top-level docs.
- **Retire, don't delete.** Move rows to a *Resolved* / *Closed* section so the record survives.
- **`##` headings in `charter.md`, `roadmap.md`, and `team-assignments.md` are a contract** with
  TOME's structured surfaces. Don't rename or reorder them.
- **A settled discussion becomes a numbered ADR** in `docs/decisions/`, indexed by hand in
  [`docs/decisions/README.md`](docs/decisions/README.md), with its Beads issue closed. Add the index
  row, and a `Status:` pointer on any earlier ADR the new one supersedes or amends — that pointer
  chain is the record. **Not** `docs/decision-log.md`: that file, like `status.md`, `issues.md` and
  `discussions.md`, is a *generated* view whose own header forbids hand-maintained tables.
- **`.beads/issues.jsonl` is what TOME reads** — it has no `bd` CLI. Run
  `scripts/install-beads-hooks.sh` once per checkout, then run `bd export -o .beads/issues.jsonl` after changing issues (**bare `bd export` writes to
  stdout and leaves the file untouched**)
  whenever the hook chain did not already refresh the export.
- **Committing `.beads/issues.jsonl` to `main` triggers the Beads → GitHub Issues sync**
  (`.github/workflows/beads-github-sync.yml`). Repo variable `BEADS_GITHUB_SYNC_ENABLED` is now
  `true`, so pushes to `main` sync live; a `workflow_dispatch` run still defaults to `dry_run=true`.
  CI bootstraps its database with `bd bootstrap` (never `bd init --from-jsonl` — bd refuses that when
  the remote has Dolt history) and pushes state back with `bd dolt push`, which is what keeps the
  sync from opening duplicate issues.
- **`bd export` is not enough — run `bd dolt push` too.** The JSONL is a passive export; CI reads the
  **Dolt** history. Committing a JSONL whose beads are not in `refs/dolt/data` makes CI see fewer
  beads than the file holds, bd refuse to auto-export, and those beads never reach GitHub Issues.

## Build & Test

```bash
make build          # go build ./... across all backend packages
make test           # go test ./... (postgres integration needs TEST_POSTGRES_DSN)
make proto-generate # regenerate Go stubs + gateway from proto; run before committing API changes
make proto-lint     # buf lint (requires ioc-enforcement-proxy-buf:dev image built by proto-generate)
make sidecar-build  # CGO c-shared .so for the Envoy filter; artifact is gitignored
make run-dev        # postgres + BFF operator only (no --profile proxy); needs SSH agent for Docker build
```

Run `bd ready` for current task order.
