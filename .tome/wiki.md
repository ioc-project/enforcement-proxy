# Ingest steering — ioc-scaling-enforcement-proxy

Instructions for the TOME ingest agent. Follow the file links with `github_get_file` /
`github_list_dir` and ground everything you write in them.

## What this project is

The **Enforcement Proxy** T3 — the **Enforcement** node of the IoC **Cognition Fabric**, in the
*Cognition Fabric for Scaling* Area, shared with the **CF** and **OXP** T3s. It is the fabric's only
**in-path** component: it mediates all L9 conversations and tool calling, submits each item to the
**Enforcing Cognition Fabric APIs**, and applies the returned **`Disposition`** — *allow*, *block*,
*modify*, or *inject*.

The one argument to keep central: the Enforcing tier *"need[s] the enforcement proxy to be
in-the-middle."* **Without this proxy, CASA and Detective Investigations can observe a MAS but never
change what it does.** Canonical: [`docs/charter.md`](../docs/charter.md).

Status: **pre-implementation** — documentation and structure only, no source code. Don't write as if
anything ships today.

## Canonical sources → wiki pages

| Repo file | Wiki target | Notes |
|---|---|---|
| `docs/charter.md` | `charter.md` | `kind: stable` — its `##` headings already match the charter template. Preserve after founding. |
| `docs/roadmap.md` + `.beads/issues.jsonl` | `roadmap.md` | `kind: stable`. Headings already match the roadmap template. See *Roadmap* below. |
| `docs/team-assignments.md` | `team-assignments.md` | `kind: stable`. Headings already match. |
| `docs/architecture.md` | `architecture.md` | The architecture of record. Richest page — synthesize, don't transcribe. |
| `docs/status.md` | `standup.md` | Newest period first; keep `standup.md`'s own `##` structure. |
| `docs/actions.md`, `docs/status.md` | `activity.md` | Current direction as prose, not a log. |
| `docs/glossary.md` | `glossary/<slug>.md` | One file per term — see *Glossary* below. |
| `docs/decisions/NNNN-*.md` + `docs/discussions.md` + `docs/decision-log.md` | `decisions/<slug>.md` | See *decision-log.md* below. |
| `docs/issues.md` | `issues/<slug>.md` | Open rows → `status: open`; Resolved rows → `status: resolved`. The *Disagreements* table also belongs here. |
| `docs/dependencies.md` | `edges/<slug>.md` | Only for cross-project edges you can confirm with `list_project_pages` / `read_project_page`. Never guess a slug. |
| `docs/specs/*.md` | `repos/<slug>/architecture.md` | Behavioural detail — keep it in the repo subtree, synthesize up top. |
| `README.md`, `docs/README.md` | `repos/<slug>/overview.md` | Orientation only. |

## Roadmap — how to retrieve it

**You have no `bd` CLI.** Ignore any `bd …` command you see in the repo's docs; those are for
humans. Read **`.beads/issues.jsonl`** with `github_get_file` — it is a committed, passive export and
your only Beads source. One JSON object per line.

Fields you need: `id`, `title`, `description`, `issue_type`, `status`, `priority`, `due_at`,
`labels`, `close_reason`, `dependencies`.

1. **Rows with `"issue_type":"epic"` are the roadmap.** Their `description` states the objective and
   its *Done:* condition — that is your source for what each workstream is for.
2. **Parent is in `dependencies`, not a top-level field.** A dep with `"type":"parent-child"` has
   `issue_id` = the child and `depends_on_id` = the parent. Group tasks under epics this way.
3. **Build order:** a dep with `"type":"blocks"` means `issue_id` is **blocked by**
   `depends_on_id`. An open issue with no unsatisfied `blocks` dep is workable now.
4. **`"type":"supersedes"`** means `issue_id` was retired in favour of `depends_on_id`. Read
   `close_reason` for why, and describe the successor — not the retired issue.
5. **`priority`**: 1 = current, 2 = next, 3 = discussion/stretch. **`due_at`** is the dated
   commitment. **`status`** is `open` or `closed`.
6. **`labels`** may be `null`. `"discussion"` marks an open question; `"hackathon"` marks demo work.
7. Cross-check against `docs/roadmap.md`'s **Milestones** and **Delivery Plan** tables for the
   narrative, owners, and MM/MS. **Prefer the JSONL for status and dates** — the tables can lag.

The headline commitment: a **working prototype + demo of end-to-end enforcement on a Kubernetes MAS
on 2026-12-04** (Q2 FY27 — the fiscal year runs Aug–Jul). Milestones M1–M8 chain to it. The
bottleneck is **M2, the Enforcing CF API contract** — unspecified, and implemented four times over.

Not sources: `.beads/embeddeddolt/`, `.beads/backup/`, `.beads/interactions.jsonl`.

## decision-log.md — how to build it

`docs/decision-log.md` is an index over two sets. Project each entry into `decisions/<slug>.md`:

- **Decided** → `docs/decisions/NNNN-*.md`. Each has `Status` / `Context` / `Decision` /
  `Consequences`. Frontmatter: `type: decision`, `title`, `status: accepted`, `kind: dynamic`. Body:
  what was decided and why, in prose, citing the ADR file. Slug from the filename minus the number
  (`0007-deployment-flavors.md` → `decisions/deployment-flavors.md`).
- **Pending** → the *Open topics* table in `docs/discussions.md`. Frontmatter: `type: decision`,
  `status: proposed`, plus `owner` from the table. Body: what must be decided and why it matters.

Rules: update an existing entry's `status` in place rather than creating a duplicate; never delete a
decided entry. **ADRs 0001 and 0002 were rewritten in place** on 2026-07-29 — the numbers are stable
but their content reversed, so don't carry forward any earlier claim that "Envoy is the sole
allow/block decision point" or that "eBPF and Wasm are correlation-only". Both are now false.

## Glossary

`docs/glossary.md` has **one `##` heading per term**, so map each heading to its own
`glossary/<slug>.md`. Frontmatter: `type: glossary`, `title`, `term`, `kind: dynamic`,
`expansion` (acronyms only), `aliases`, `term_kind`, `status: current`.

Highest-value terms for a newcomer: **GATS**, **Disposition**, **Enforcing / Active / Analytics
Cognition Fabric APIs**, **L9**, **OXP**, **CF**, **CE**, **Cognition Store**, **trajectory**,
**white-box**, **black-box**, **mediation**, **Cilium**, **interceptor SDK**, **MAS**, **T3**,
**gray-box**. Skip industry-standard terms (REST, gRPC, JSON, Kubernetes).

Watch two easily-confused pairs: **CF** is both the fabric and the peer T3; and the **OpenTelemetry
SDK** (white-box instrumentation) is *not* the **interceptor SDK** (a mediation data path).

## The other templates

| File | Feeds | Contract |
|---|---|---|
| `docs/architecture.md` | `architecture.md` | Sections: the diagram, the three API tiers, the submit/`Disposition` loop, signals consumed, data paths, operating models, alignment, progress, ADR index, risks. |
| `docs/dependencies.md` | `edges/`, `architecture.md` | Relation vocabulary: `blocks`, `depends on`, `supersedes`, `duplicates`, `contradicts`, `relates to`, `part of`. |
| `docs/issues.md` | `issues/` | Open / Disagreements / Resolved. Disagreements are first-class — surface them. |
| `docs/discussions.md` | `decisions/` (proposed) | Open topics + *Resolved into decisions*. |
| `docs/status.md` | `standup.md` | Per period: Headline, Shipped, On track, At risk / slipped, Asks. |
| `docs/actions.md` | `activity.md` | Open / Closed, each with a named owner and due date. |
| `docs/specs/` | `repos/<slug>/architecture.md` | Mediated paths, the disposition loop, the audit record, the API tiers. |

## Emphasize

- **The dependency argument**: the Enforcing tier — and therefore CASA and Detective
  Investigations — cannot exist without this in-path proxy. This is the project's reason to exist.
- **Block, amend, *and* inject.** Not a gate. `modify` and `inject` are what the fabric asks for, and
  a wrong amendment is a distinct and worse failure mode than a wrong block — it is silent.
- **White-box vs black-box.** Black-box (proxy propagates traces via eBPF/Envoy filters) is the
  adoption story, not a fallback: it means enforcing on a MAS you did not write.
- **Four flavors, one contract**: sidecar+Envoy (Kubernetes default), eBPF, **Cilium**, and the
  **interceptor SDK** (dev/test, and the adoption accelerator).
- **The proxy enforces and consumes signals** — from OXP trajectories and the Cognition Store. CEs
  decide; the proxy applies.
- **Honest gaps**: the `Disposition` contract is unspecified; there is no agreed reference MAS; four
  charter KPI targets are unconfirmed.

## Ignore

- `.beads/embeddeddolt/`, `.beads/backup/`, `.beads/interactions.jsonl` — generated issue-store data.
- `.claude/`, `.codex/`, `.agents/`, `.beads/hooks/` — agent tooling, not product.
- The managed `<!-- BEGIN BEADS … -->` blocks in `AGENTS.md` / `CLAUDE.md`, and any `bd …` command.
- `backend/`, `frontend/`, `wasm/`, `sdk/`, `deployments/`, `scripts/` READMEs describe **intended**
  contents. They are structure-only — don't write about them as if code exists.
