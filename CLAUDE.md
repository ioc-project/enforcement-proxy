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
implement both — the **AgentBridge** (**the default flavor** since ADR 0023 and December's lead
deliverable; the only flavor not on HTTP, it terminates SLIM sessions on both sides and relays,
because SLIM's end-to-end MLS encryption makes every network position payload-blind — ADR 0010),
sidecar + Envoy filter (serving Kubernetes, **the primary production substrate**), a container
supervisor running as PID 1 in the agent's container for MAS deployed without Kubernetes, Cilium,
eBPF, and an in-process interceptor SDK for dev/test. Two operating models: white-box (the MAS is
instrumented with an OpenTelemetry SDK) and black-box (the proxy propagates traces itself via eBPF or
Envoy filters). Both emit to CF ingestion.

**One core, three adapters.** Since ADR 0021 the **mediation adapter is the only per-flavor
component** — it terminates how traffic arrives and expresses `block` in the local transport (a local
403 in Envoy; on SLIM, the transport-native forms in `docs/specs/slim-mediation.md` — **note that
silent non-delivery is explicitly *not* an acceptable `block` there**, so the publish case is
non-republication *plus* a fabric-origin denial to the sender; the **supervisor's form is
unspecified** and is described two incompatible ways across the docs — a *refused listener* here and
in the glossary, a *403-analogue via the standalone proxy* in `docs/architecture.md` — which is an
open question, not a settled mechanism). Everything else
is shared: the mediation core, the Enforcement client, the evidence writer, and — conditional on the
operating model rather than the flavor — the tracing emitter and `traceparent` handling. The three
**named** adapters are the **AgentBridge**, the **Envoy filter adapter**, and the **supervisor
adapter**; read the count precisely — there are **five adapter slots for six flavors**, since Cilium's
and the SDK's are deferred and unnamed and **eBPF has none at all** (no established way for
host-level eBPF alone to apply a `Disposition`, and since ADR 0018 the proxy only *consumes* eBPF
signal). See `docs/architecture.md` §"Six flavors, five adapter slots". The
AgentBridge may optionally run beside a **containment layer** (ADR 0022): a kernel-enforced egress
allow-list plus a SOCKS5 exit gate, off by default, with AGNTCY SHADI as its first implementation. It
**contains but does not mediate** — never terminates TLS, so no `Disposition` and no audit record, and
ADR 0019's coverage boundary is unchanged. **That optionality is verified, not assumed** (ADR 0025,
checked against SLIM's shipped source): a first-class SLIM app mediates with SLIM alone, so nothing in
the mediation path needs the sandbox.

**The AgentBridge has two mediation modes, and the relay is the one every other claim means.** Since
ADR 0026: the **relay** — terminate a session on each side and republish — is the default and
December's bar; the **Hosted AgentBridge** runs the mediation core in-process inside AGNTCY's
`agentbridge`, above MLS where the plaintext already is, which removes the MLS-termination trade
entirely. It is **after December** (`P11`, `-02j.8`), gated on AGNTCY publishing a seam it does not
publish today, **cooperative** (so non-bypassability is *none by design*, unlike the relay's
admission-controlled position), **per-agent** rather than per-domain, and containment is a
**precondition** of it rather than an option — SHADI's `agentbridge` refuses to start outside a SHADI
sandbox. It is a **mode, not a seventh flavor**: every "six flavors" / "implemented six times" /
"sixfold rework" count in this repo stays correct, and ADR 0021's three adapters stay three. It is
also **not** ADR 0010's rejected data-plane hook, which sat *below* MLS in a routing node.

**December carries one CF contract, not two.** Since ADR 0024 the whole tracing workstream is
unscheduled — the contract spec included — so the December prototype is **Enforcement only** and its
evidence is the **audit record** alone (`-06w`). `ioc.cf.tracing.v1` and the `traceparent` obligations
stay architecture of record with no date, and `trace_id` stays in the *Enforcement* request as the
join key: **emission left, correlation identity did not.** One consequence to state rather than
discover — because the two operating models differ only in who produces the trace, December cannot
demonstrate a white-box/black-box difference at all. Black-box *mediation* is the adoption argument
and still ships; black-box *tracing* does not.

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
- ~~"the SLIM mediation endpoint"~~ → the component is the **AgentBridge**, the SLIM instance of the
  **mediation adapter**; "filter adapter" named only the Envoy one. The name is retired **in place** —
  ADR 0010 keeps its filename and title, so historical references still resolve. Distinct from AGNTCY
  SHADI's own released `agentbridge`, which is a per-agent interconnect, not a mediator. (ADR 0021,
  2026-08-31.)
- ~~"sidecar + Envoy is the default flavor"~~ → the **AgentBridge** is the default flavor and
  December's lead deliverable. **Kubernetes is still the primary production substrate**, served by the
  Envoy flavor — those were always two claims in one sentence, and only the first moved. December still
  carries three flavors and 2026-12-15 does not move. (ADR 0023, 2026-08-31; re-targets 0016's
  sequencing, retires the claim in 0007 and 0005.)
- ~~"the supervisor mediates using the standalone Go proxy data plane"~~ / ~~"the AgentBridge's
  runtime is open"~~ / ~~"the mediation core is Go"~~ → **the data-plane language is Rust.** The
  supervisor's observation prototype always was, and since ADR 0028 the **mediation core and all
  three mediation adapters** — AgentBridge, Envoy filter, supervisor — are Rust, while the **control
  plane, the `ioc-proxy-controller` audit BFF and schema ownership stay Go** and the journal crosses
  that boundary as an **RPC** rather than a shared database driver (ADR 0029). The AgentBridge
  specifically is a **native Rust** SLIM application built against `agntcy/slim`'s crates rather than
  the UniFFI bindings (ADR 0027, closing `-02j.3` ahead of its date). What survives from the earlier
  correction is the structural claim: the supervisor packages the same mediation core as an entrypoint
  rather than a sidecar. **Two costs travel with this and must not be dropped:** PR #300's ~2,200
  reviewed Go lines are **superseded deliberately**, and the **Envoy filter adapter has no
  established Rust host** — that is why `-8pu` stays open, and it lands on the primary production
  substrate. (Corrected 2026-08-31 for the language never having been decided; **decided 2026-09-07**
  by ADR 0027/0028/0029.)
- ~~"tracing is a December deliverable"~~ / ~~"December carries both CF contracts"~~ / ~~"the December
  demo shows an end-to-end correlation trail into CF ingestion"~~ → **tracing is unscheduled**, the
  contract spec included, and December carries **Enforcement only** with the **audit record** as its
  sole evidence surface. Retired with it: the *Trace completeness in CF* KPI, and any claim that
  December demonstrates a **white-box/black-box difference** — the two differ only in who produces the
  trace. Deferred, not dropped; `trace_id` stays in the Enforcement request. (ADR 0024, 2026-08-31;
  completes the direction ADR 0018 started, amends 0008, 0009, 0016, 0018.)
- ~~"no build system exists yet"~~ / ~~"pre-implementation everywhere"~~ → `backend/` builds and tests
  (Go module, `Makefile`, buf codegen, Docker/Compose), and `ioc-proxy-controller` runs as a read-only
  audit BFF over PostgreSQL. The Envoy filter adapter and mediation core now exist
  (`feat/envoy-mediation-core`, 2026-09-02); flavor descriptions for the AgentBridge, supervisor, and
  eBPF paths remain specification. (2026-08-28 code, docs corrected 2026-08-31; Envoy adapter added
  2026-09-02.)
- ~~"a SLIM moderator need not participate in the channel"~~ / ~~"SLIM says a moderator may 'serve
  solely as a channel moderator'"~~ → the quotation **no longer resolves to any AGNTCY source** (a
  GitHub-wide search returns only our own ADR 0010), and the shipped implementation **contradicts** the
  non-participation reading: a moderator subscribes to the data channel and holds the group keys. ADR
  0010's *admission-control* point stands, and the group hub in fact **requires** the moderator to read
  payloads. The broader lesson is the one to carry: this architecture of record cites a **moving
  external document**, so verify against the source rather than re-citing the ADR. (ADR 0025,
  2026-09-02; corrects 0010 in place.)
- ~~"the AgentBridge's non-bypassability is strong, full stop"~~ → it is **strong in design and
  contingent in fact**. The claim needs SLIM's control plane to own who may subscribe to what, and that
  ACL could not be found shipped — `agntcy/slim` #1554 describes the current state as *"any service
  connected to a SLIM node can subscribe to any name without restriction"*, and #1550/#1554 are closed
  as `completed` but were not locatable. **Mediation is unaffected; only the rating is.** Do not write
  "non-bypassable" about this flavor without the contingency, and do not count admission control in a
  KPI or demo narrative until AGNTCY confirms it. Note the symmetry: the same missing check is how the
  proxy is steered into path. (ADR 0025, 2026-09-02; `-t5u`, a named question on `-8gt`.)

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

A build system exists. From the repo root:

```bash
make build            # cd backend && go build ./...
make test             # cd backend && go test ./...
make proto-generate   # buf codegen via scripts/proto-generate.sh
make docs-beads-check # docs/Beads consistency — links, anchors, TOME headings, JSONL shape
make enforcement-proxy-runtime-config # Render the opt-in local enforcement runtime
```

**What exists is narrow.** A Go module under `backend/`, the `ioc-proxy-controller` audit BFF (gRPC
plus a read-only HTTP gateway over PostgreSQL), reusable CF client/service modules
(`pkg/cfenforcement`, `internal/core/enforcement`) covering the reference-only `allow`/`block`
lookup, and — since `feat/envoy-mediation-core` — the **Envoy filter adapter**
(`cmd/ioc-sidecar-core`, built with `-tags envoy`) and the transport-neutral **mediation core**
(`internal/core/mediation`, `internal/filter`, `internal/sidecar`). **No tracing is emitted; the
AgentBridge, supervisor, and eBPF flavors do not yet exist.**

The contract still gates the rest: specify the Enforcement contract (`-2my.1`), then the adapters.
`-x3h` (may the proxy ever decide locally?) was **settled 2026-08-12** by ADR 0012 — it may not.
Note two live schedule defects rather than assuming the order below is current: `-0w8` (M1 `-qmp.1`
is dated a week *before* `-2my.1`, which blocks it) and, since ADR 0023, `-qmp.1` bootstraps the
**Envoy** filter skeleton while the lead flavor is now the AgentBridge. Run `bd ready`.
