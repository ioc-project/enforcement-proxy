# TOME Ingest Steering — ioc-scaling-enforcement-proxy

Use `github_get_file` / `github_list_dir`. Do not run `bd`; TOME only has the committed Beads
export at `.beads/issues.jsonl`.

## Project Frame

The **Enforcement Proxy** is the **Enforcement** node of the IoC **Cognition Fabric**. It is the
fabric's only in-path component: it mediates L9 conversations and tool calls, submits each item to
the **Enforcing Cognition Fabric APIs**, and applies the returned `Disposition`. `allow` and `block`
are the initial delivery; `modify` and `inject` remain the target but are **deferred, not dropped**
(ADR 0013, 2026-08-12).

Three bands (`specs/architecture.pptx`): **MAS** (black-box, not owned) → **AI Agent Pod** (the agent
workload — with an SDK or unchanged — plus our sidecar; traffic arrives transparently or by
delegation) → **CF**, a peer T3 owning ingestion, trajectories, and decisions. The proxy lives in the
pod, **not** inside the fabric.

It has **two contracts, both with CF, both outbound**: **Enforcement** (`ioc.cf.enforcement.v1` — submit, wait for
a `Disposition`) and **Tracing** (`ioc.cf.tracing.v1` — emit correlated traces into CF ingestion,
emit-only, returns an `IngestAck`). **There is no third contract and no fabric read path:** CF
attaches trajectory context to the submitted item, and the Cognition Engines — not the proxy — read
the Cognition Store. It does **not** send traces to OXP, and OXP is **not** a dependency of this T3
(ADR 0009).

Keep the central argument sharp: without this proxy, CASA and Detective Investigations can observe a
MAS but cannot change what it does.

**Status, corrected 2026-09-04.** This read *"Status is **pre-implementation**: documentation and
structure only, no shipping code"*, which is one of the claims `CLAUDE.md` explicitly retires. State
it precisely instead, because both halves matter:

- **Code exists and runs.** `backend/` is a Go module that builds and tests (`make build`,
  `make test`), with the `ioc-proxy-controller` audit schema owner — gRPC reads and an internal
  append-only journal RPC, plus a read-only HTTP gateway over PostgreSQL — reusable CF client and service modules (`pkg/cfenforcement`,
  `internal/core/enforcement`), buf codegen, and Docker/Compose.
- **A Go HTTP mediation prototype exists and runs.** PR #300 added the Envoy shared-library adapter,
  reference-only CF submission, `allow`/`block` application and final-record journalling to the
  controller over internal gRPC; the sidecar does not open PostgreSQL;
  it has been validated against a local CF deployment. It is the supported Go data-plane
  implementation under ADR 0030. Rust is limited to Envoy-hosted Proxy-Wasm extensions and is not
  the mediation host. The Go adapter implements ADR 0029's bounded asynchronous journal — final
  records queue in memory, retry delivery to the controller, and expose counted drops — so journal
  availability does not gate enforcement. Nothing emits tracing. Therefore the flavor descriptions remain target-state
  descriptions, not claims that every production adapter is implemented.
- **Evidence has an external contract gap.** CF's current `GetDispositionResponse` does not carry a
  disposition reason. The v1 journal keeps and persists that field when supplied, but accepts its
  absence for `block` and `modify` until CF carries one; the writer must not invent evidence.
- **`ioc.cf.enforcement.v1` is published by CF**, not by us, and is already vendored and called
  (`ioc-scale-cfn-svc`, pinned 2026-08-21). Do not describe either CF contract as unwritten.

## Sources

| Source | Wiki target | Rule |
|---|---|---|
| `docs/charter.md` | `charter.md` | Stable record; preserve heading shape. |
| `docs/architecture.md` | `architecture.md` | Architecture of record; synthesize durable design, not live status. |
| `.beads/issues.jsonl` + `docs/roadmap.md` | `roadmap.md` | Generate from Beads epics only; `docs/roadmap.md` is the snapshot and recipe. |
| `.beads/issues.jsonl` + `docs/issues.md` | `issues/<id>.md` | Generate risk/issue/disagreement pages from Beads labels. |
| `.beads/issues.jsonl` + `docs/discussions.md` + `docs/decisions/` | `decisions/<slug>.md` | ADRs are accepted decisions; Beads discussion rows are proposed decisions. |
| `docs/dependencies.md` | `edges/<slug>.md`, `architecture.md` | Use only confirmed project-level edges; generate internal build edges from Beads. |
| `.beads/issues.jsonl` + `docs/status.md` | `status.md` | Generate current health, risks, open decisions, and ready work from Beads. |
| `docs/actions.md` + `.beads/issues.jsonl` | `activity.md` | Current direction and commitments, not a chronological log. |
| `docs/team-assignments.md` | `team-assignments.md` | Stable roster and ownership. |
| `docs/glossary.md` | `glossary/<slug>.md` | One page per `##` term. |
| `docs/specs/*.md` | `repos/<slug>/architecture.md` | Behavioral detail for the repo subtree. |
| `README.md`, `docs/README.md` | `repos/<slug>/overview.md` | Orientation only. |

## Beads Export Rules

Read `.beads/issues.jsonl` as JSON Lines. Useful fields: `id`, `title`, `description`, `notes`,
`issue_type`, `status`, `priority`, `due_at`, `labels`, `close_reason`, `dependencies`.

- `issue_type: epic` rows are the roadmap. Ignore non-epic rows when building `roadmap.md`.
- `dependencies[].type: parent-child` groups tasks under epics.
- `dependencies[].type: blocks` means `issue_id` is blocked by `depends_on_id`.
- `dependencies[].type: supersedes` means `issue_id` retired in favor of `depends_on_id`; use
  `close_reason` for why.
- Priority maps to roadmap tier: `1` current / critical path, `2` next, `3` discussion or stretch.
- Labels matter: `discussion`, `open-question`, `risk`, `disagreement`, `severity:*`.
- Beads wins for status, owner, priority, due date, dependencies, and closure.

Ignore `.beads/embeddeddolt/`, `.beads/backup/`, and `.beads/interactions.jsonl`.

## Page Build Rules

### Roadmap

Generate `roadmap.md` from Beads epic rows only: active epics, critical path, completed/retired
epics, and delivery shape. Keep the fixed delivery target: **prototype + demo on 2026-12-15**
(Q2 FY27; fiscal year is Aug-Jul). Individual epic targets may land earlier to leave
integration buffer. The current bottleneck is the published Enforcement contract's remaining field
gaps and the implementation of its first mediation path. Tracing (`ioc.cf.tracing.v1`) remains
architecture of record but is unscheduled after December; it is not a current delivery bottleneck.
The target shape is six flavors — sidecar+Envoy, eBPF, Cilium, the container supervisor, the
interceptor SDK, and the AgentBridge — implementing the two CF contracts, but only the Envoy/Go
Enforcement path and audit foundation exist today. Derive owner from the Beads `assignee` field
when set; fall back to
`docs/team-assignments.md`, not to an area heuristic — Jean holds global architecture, the
**AgentBridge** (the default flavor since ADR 0023) and sidecar+Envoy flavors and the black-box trace
path (no longer eBPF-based — ADR 0018), Corentin the container-supervisor and Cilium flavors plus
deployment tooling and L9, Rafael the two contracts, the UIs and tracing/observability.

### Issues

Generate `issues/<short-beads-id>.md` for rows with `risk`, `disagreement`, `issue_type: decision`,
or migrated risk/disagreement markers in `description` / `notes`. Do not generate issue pages for
ordinary engineering tasks.

Frontmatter: `type: issue`, `kind: dynamic`, `title`, `status`, `beads_id`, `issue_kind`,
`severity`, `owner`, `priority`, `labels`, optional `due_at`, optional `superseded_by`.

### Decisions

Accepted decisions come from `docs/decisions/NNNN-*.md`; slug from filename without the number.
Pending decisions come from open Beads rows with `discussion`, `open-question`, or
`disagreement`, plus explicit `OPEN:` questions in epics. Do not duplicate a pending page when an
accepted ADR already settles the topic.

ADRs 0001 and 0002 were rewritten in place on 2026-07-29; do not carry forward earlier claims that
Envoy is the sole allow/block decision point or that eBPF/Wasm are correlation-only. **ADR 0002 was
then superseded by ADR 0009** the same day: its propagation-mechanism claim stands, but traces go to
**CF ingestion** over `ioc.cf.tracing.v1`, not to OXP. Do not generate a page that says the proxy
emits to OXP or that OXP is a dependency.

**ADR 0009's consequences were amended on 2026-07-30** against `specs/architecture.pptx`: the proxy
has no fabric read path. Do not generate a pending-decision page for `-m5z` (where trajectory context
enters the enforcement path) or `-ezb` (which CF surface exposes the Cognition Store) — both are
closed, and neither is an open question for this T3.

### Edges

Create edge pages only for confirmed cross-project relationships in `docs/dependencies.md`.
Resolve external endpoints with `list_project_pages` / `read_project_page`; never invent slugs.
Direction follows the graph: source is provider/blocker/container, target is affected project.

Use relation vocabulary: `blocks`, `depends on`, `supersedes`, `duplicates`, `contradicts`,
`relates to`, `part of`.

### Activity

`activity.md` summarizes current direction, next work, recent outcomes, and asks from
`docs/actions.md` plus linked Beads records. Treat `docs/actions.md` as a Beads-derived next-task
snapshot, not a second tracker. Owner rule: prefer the Beads `assignee` when set, else derive from
domain — Architecture Proxy = Jean, L9 = Corentin,
tracing and observability = Rafael.

### Status

`status.md` is generated from Beads. Keep it short: health, next milestone, recently completed
items, open risks, open decisions / asks, and ready next work. Do not recreate weekly status logs.

### Glossary

Split `docs/glossary.md` by `##` heading. Frontmatter: `type: glossary`, `title`, `term`,
`kind: dynamic`, `expansion` for acronyms, `aliases`, `term_kind`, `status: current`. Skip
industry-standard terms unless project-specific.

## Emphasize

- Enforcing tier depends on this in-path proxy.
- The proxy applies a `Disposition`, not just a gate — but say **`allow` and `block` for the initial
  delivery**, with `modify` and `inject` as the **deferred target** (ADR 0013). Do not generate a page
  claiming the proxy amends or injects today.
- **CF, not the proxy, calls the Cognition Engines.** The proxy holds no CE connection, no CE registry
  and no CE chain (ADR 0015). Do not generate a page saying the proxy dials a CE or orchestrates a CE
  chain.
- **Two outbound contracts and nothing else.** The proxy enforces and emits; CF and the Cognition
  Engines hold the context and make the decisions. Do not describe the proxy as reading trajectories
  or the Cognition Store — it has no read path.
- The load-bearing idea is *one in-path node, two outbound contracts to CF* — **not** the three-tier
  ladder, which is background (Enforcing is simply the only tier that needs us).
- White-box and black-box are both first-class; black-box is the adoption story and the depicted case.
- **December carries one CF contract, not two** — tracing is unscheduled since ADR 0024 (the spec
  included), so the prototype is Enforcement-only with the audit record as its sole evidence surface.
  `ioc.cf.tracing.v1` stays architecture of record with no date. Do not render tracing as December work.
- **Target shape: six flavors, two contracts.** Sidecar+Envoy, eBPF, Cilium, the container
  supervisor, the interceptor SDK, and the AgentBridge are intended to implement both Enforcement
  (`ioc.cf.enforcement.v1`) and Tracing (`ioc.cf.tracing.v1`). **Current state:** only the Go
  Envoy/Enforcement path and audit foundation exist; no flavor emits tracing yet. Do not render the
  target shape as six implemented adapters.
  Orthogonal to the flavor: traffic arrives **transparently or by delegation**. The container
  supervisor is the no-Kubernetes path — PID 1 in the agent's container, an image change rather than a
  code change, so the workload stays black-box.
- The SLIM flavor is the only one **not on HTTP**, and the claim to state carefully: it *terminates*
  SLIM sessions on both sides and relays. It does not intercept them, because SLIM's end-to-end MLS
  encryption leaves every network position with metadata and ciphertext only. Its cost, which must
  not be omitted, is that governed traffic is encrypted between each agent and the enforcement domain
  rather than between the agents themselves (ADR 0010). Since ADR 0026 that is the **relay** mode, one
  of **two**: a **Hosted AgentBridge** mode mediates in-process inside AGNTCY's `agentbridge`, above
  MLS, and is a target **after December** gated on AGNTCY. A **mode, not a seventh flavor** — render
  six flavors, and read every other AgentBridge claim (defaulthood included) as the relay.
- Two claims about the AgentBridge were corrected on 2026-09-02 by ADR 0025 and must not be rendered
  in their old form. Its **non-bypassability is "strong in design, contingent in fact"** — the
  subscription ACL the claim needs could not be found shipped (`t5u`), so never render
  "non-bypassable" without the contingency. And the **containment layer's optionality is verified**,
  not merely asserted: a first-class SLIM app mediates with SLIM alone, so nothing in the mediation
  path needs the sandbox — though it is a **precondition** of the hosted mode.
- Evidence is a pillar, not a footnote: one record per mediated item with submitted form, disposition,
  applied form, and trace ID.
- CF is the only contract counterparty; OXP is an area peer with no interface to us.
- Honest gaps: Enforcement fields absent from CF's published v1 (workspace/item identity, transport
  and SLIM addressing, deciding-CE identity, and the `extra` key registry), the OTel→
  `ioc.cf.tracing.v1` mapping, reference MAS, KPI targets, latency budget, and the adapters still in
  target-state. Enforcement is published and consumed; Tracing is specified as architecture of
  record but remains unscheduled and not emitted by the current prototype.

## Ignore

- Agent/tooling folders: `.claude/`, `.codex/`, `.agents/`, `.beads/hooks/`.
- Managed Beads blocks in `AGENTS.md` / `CLAUDE.md`.
- Structure-only component READMEs under `frontend/`, `wasm/`, and `sdk/`; do not describe them as
  implemented code. *Corrected 2026-09-04: this line also listed `backend/`, `deployments/` and
  `scripts/`, and those three are **not** structure-only — `backend/` builds and tests, `deployments/`
  carries a working Compose file and Dockerfile, and `scripts/` holds the most non-Go code in the
  repo. `backend/bpf/` is still structure-only, and its README additionally contradicts ADR 0018 —
  treat that file's "load-bearing" and "elevated privileges" claims as stale, not as source.*
