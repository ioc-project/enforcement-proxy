# Actions

<!-- kind: generated · source of truth: Beads ready/open tasks -->

This page is a static snapshot of the next work to do, generated from Beads. It is intentionally
short: epics live in [`roadmap.md`](roadmap.md), status lives in [`status.md`](status.md), and durable
task state lives in Beads.

Snapshot date: **2026-09-14**. This snapshot includes the ADR 0030 language correction and the
Beads reconciliation performed after it; historical rows remain below under *Resolved* and
*Unscheduled* rather than being deleted.

**Language update — 2026-09-10:** ADR 0030 supersedes the native-Rust placement recorded in older
rows. The mediation core and named adapters use Go; `-02j.3` remains closed.

## Generation Rules

Use Beads as the source of truth:

```bash
bd ready --json
bd blocked --json
```

- Include non-epic Beads rows that are ready now or directly unblock the roadmap.
- Exclude documentation-maintenance rows and closed rows.
- Group implementation work separately from decisions, risks, and project hygiene.
- Use Beads for title, priority, status, due date, parent epic, and blocker state.
- **Prefer the Beads `assignee` when one is set.** After the 2026-08-14 ownership rebalance the
  fallback should rarely fire — see [`team-assignments.md`](team-assignments.md). `bd` usernames are
  `jdiaconu`, `copasseron`, `rafaelsi` (`ioc-scaling-enforcement-proxy-1jo`).
- If this page drifts, update Beads first, then regenerate the snapshot.

## Ready Implementation Tasks

| Pri | Task | Owner | Beads ID | Parent epic | Due | Why next |
|---|---|---|---|---|---|---|
| P1 | Carry transport discriminator + SLIM addressing in the Enforcement contract | Rafael | `ioc-scaling-enforcement-proxy-02j.5` | `02j` AgentBridge | 2026-09-11 | **Newly December work** ([ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)) and the earliest-dated SLIM item. Blocks both the relay (`02j.1`) and the Enforcement contract (`2my.1`), so it is where the SLIM pull-in touches the critical path. |
| P1 | Security review: terminating MLS at the enforcement domain | Jean | `ioc-scaling-enforcement-proxy-02j.4` | `02j` AgentBridge | 2026-09-25 | **Newly December work** ([ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)). Gates the SLIMRPC relay (`02j.1`) and must land early enough that the answer can still change the build. |
| P1 | Open the AGNTCY engagement for the SLIM flavor | Jean | `ioc-scaling-enforcement-proxy-8gt` | — (risk) | 2026-09-25 | The project's only counterparty outside the IoC portfolio, now on the December critical path with no engagement opened. Highest-probability cause of a December slip. |
| P1 | Define AuditRecord v1 schema and TraceItem parity | Rafael | `ioc-scaling-enforcement-proxy-06w.1` | `06w` Request logging & audit | - | Ready and now the December evidence path; the audit record is required to make `allow`/`block` demonstrable while tracing remains unscheduled. |
| P1 | Operator discovery + sidecar injection | Corentin | `ioc-scaling-enforcement-proxy-9xf.2` | `9xf` Control plane / operator | 2026-10-16 | Ready mediation work; the closed `qmp.1` Envoy foundation is no longer listed as blocked. |
| ~~P1~~ | ~~Decide which runtime hosts the SLIM mediator~~ | Jean | `ioc-scaling-enforcement-proxy-02j.3` | `02j` AgentBridge | ~~2026-10-09~~ | **Settled 2026-09-07** by [ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md) — **native Rust** — with [ADR 0028](decisions/0028-rust-is-the-data-plane-language.md) drawing the wider boundary (data path Rust, control plane and BFF Go) and [ADR 0029](decisions/0029-the-audit-journal-is-an-rpc-not-a-shared-database.md) making the journal an RPC. Bead closed, ahead of its date. Struck through; kept per *retire, don't delete*. |
| P2 | Demo MAS scenario with a shared intent and an intentional misalignment | Jean | `ioc-scaling-enforcement-proxy-58t.1` | `58t` Reference demo | - | Gives the December demo a deterministic story and violation to enforce. |
| P2 | Minimal enforcement data-path: intercept, allow/block, traceparent | Jean | `ioc-scaling-enforcement-proxy-58t.2` | `58t` Reference demo | - | Provides the standalone demo path before the full Kubernetes stack exists. |

**Not listed here on purpose:** the **interceptor SDK** track (`ifh.1`, `j3c.1`–`j3c.6`) is ready but
unscheduled at P3 since the 2026-07-30 rebaseline — see *Planned (Unscheduled)* in
[`roadmap.md`](roadmap.md). It stays out of this snapshot until it gets a date. The **Cilium** flavor
(`edg`) is dated **2027-01-29**, so its children are January work, not next work — as is SLIM's
group-channel child (`02j.2`), deferred out of December by
[ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md).

**Changed on 2026-08-14:** SLIM's other children are no longer January work. `02j` moved into the
December prototype, so `02j.4`, `02j.3` and `02j.5` are dated ahead of the `02j.1` relay build and
appear above. **The 2026-09-07 runtime note is historical:** [ADR 0030](decisions/0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)
superseded the native-Rust choice recorded in [ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md)
and [ADR 0028](decisions/0028-rust-is-the-data-plane-language.md) on 2026-09-10. The current
AgentBridge target uses the shared Go core and SLIM bindings; the journal remains an RPC to the Go
controller ([ADR 0029](decisions/0029-the-audit-journal-is-an-rpc-not-a-shared-database.md)). The
`02j.3` row stays struck through because it is closed; `8pu` remains open for the shared-core and
adapter integration question, not because a Rust mediation host is required.

## Decisions And Risks To Resolve

| Pri | Item | Beads ID | Owner | Why next |
|---|---|---|---|---|
| P1 | Confirm the p95 latency budget for live mediation | `ioc-scaling-enforcement-proxy-bpj` | Jean | Bounds synchronous CE calls and fail-open/fail-closed behavior. |
| ~~P1~~ | ~~Decide whether the proxy may ever decide locally, or only apply CE dispositions~~ | `ioc-scaling-enforcement-proxy-x3h` | Jean | **Settled 2026-08-12** by [ADR 0012](decisions/0012-the-proxy-only-applies-it-never-decides-locally.md) — the proxy only applies, it never decides. Bead closed. `2my.1` remains blocked; its dependency set is the actionable contract work. |
| P1 | Define audit requirements for modify/inject correctness | `ioc-scaling-enforcement-proxy-9fx` | Jean | Prevents silent corruption when the proxy amends an L9 interaction. |
| ~~P1~~ | ~~Choose the supervisor interception mode (delegated env-var proxy vs transparent in-netns redirect)~~ | `ioc-scaling-enforcement-proxy-df5.1` | Corentin | **Settled 2026-08-28** by [ADR 0017](decisions/0017-the-container-supervisor-mediates-transparently-only.md): **transparent in-netns redirect only** — the delegated env-var mode does not ship at all, so where a host refuses the added capability the flavor is *unavailable* rather than degraded. There is no second mode left to defer, and `df5.2` builds one path rather than two. Struck through 2026-08-31; kept per *retire, don't delete*. |
| P2 | Version the submit contract independently from the evolving L9 schema | `ioc-scaling-enforcement-proxy-ses` | Corentin | Keeps L9 schema churn from breaking every data path. |
| P1 | Draw the shared mediation abstraction before Envoy, Cilium, the supervisor, and the AgentBridge diverge | `ioc-scaling-enforcement-proxy-8pu` | Jean | Avoids duplicate submit/apply logic across deployment flavors — four non-SDK data paths now. **ADR 0016 raises it again:** December now builds three flavors, one of them not on HTTP, so the abstraction must be **transport-neutral by `02j`**, not merely right by `df5`. **Bounded by [ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md):** the mediation adapter is now the only per-flavor component, so duplication has exactly one place it can occur. **And [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) makes it structural:** the AgentBridge is built first, so the core is written against the non-HTTP adapter rather than retrofitted to it. Severity corrected to high on 2026-08-31 to match the bead's own notes. |
| P2 | Decide where white-box OTel spans map onto `ioc.cf.tracing.v1` | `ioc-scaling-enforcement-proxy-4hf` | Rafael | Determines whether white-box adopters keep their existing OTel pipeline, and whether the two operating models share one emit implementation. |
| P2 | **RISK: the AgentBridge’s non-bypassability rests on a SLIM subscription ACL we cannot find shipped** | `ioc-scaling-enforcement-proxy-t5u` | Jean | *Added 2026-09-04.* [ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md) could not confirm the controller-pushed subscription policy the *“strong”* rating needs; `agntcy/slim` #1554 states that *“any service connected to a SLIM node can subscribe to any name without restriction”*, and #1550/#1554 are closed as `completed` but were not locatable. **Mediation is unaffected; only the rating is.** Belongs on the `8gt` engagement agenda **now**, not in January — it gates a claim the **default** flavor is presented with, and the same missing check is how the proxy is steered into path at all. |
| P2 | **Hosted AgentBridge mode** — mediate in-process inside AGNTCY’s `agentbridge` | `ioc-scaling-enforcement-proxy-02j.8` | Jean | *Added 2026-09-04.* [ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md), dependency `P11`, due 2027-01-29 — **after December**, and a **mode rather than a seventh flavor**. Gated on AGNTCY publishing a `RequestHandler`/`AgentExecutor` seam out of a binary crate, which it does not publish today, so this is a **feature request** unlike `P9`/`P10`. Cooperative, so non-bypassability is *none by design*; containment is a **precondition** rather than an option. Now carries a graph edge on `8gt` and an assignee, both added 2026-09-04. |

## Near-Term Blocked Work

| Pri | Blocked task | Owner | Beads ID | Waiting on |
|---|---|---|---|---|
| P1 | **Reconcile** `ioc.cf.enforcement.v1` against CF's published v1 and raise the field gaps | Rafael | `ioc-scaling-enforcement-proxy-2my.1` | **Nine** open deps — `2my.3`–`2my.7`, `2ex`, `4t7`, `xw9`, `02j.5`. *Corrected 2026-09-04: read "Ten open deps — … `4mm` …" until then; `4mm` closed 2026-08-24.* **And re-scoped the same day: CF published the contract** (`ioc-scale-cfn-svc`, pinned in `backend/go.mod` at 2026-08-21; `backend/pkg/cfenforcement` already calls it), so `2my.5` and the `extra` envelope's *form* have **landed**, `4t7` becomes "does `GetInfo` exist? — no", and `2ex`/`2my.3`/`02j.5` plus the deciding-CE identity are **fields absent from a published `v1`**. Eight of the nine remaining deps are cross-team agreements, not work — the one exception, `2my.7`'s key registry, is ours alone and blocked by nobody. *Not* ready despite `x3h` being settled; the actionable head is its blocker set (`ioc-scaling-enforcement-proxy-c8w`). |
| P1 | Apply allow and block on a live L9 interaction | Jean | `ioc-scaling-enforcement-proxy-qmp.2` | `2my.1` |
| P3 | Interceptor SDK mediated interaction with no cluster | Rafael | `ioc-scaling-enforcement-proxy-ifh.1` | `2my.1` — and a schedule; `ifh` is unscheduled |
| P1 | SLIMRPC relay: A2A and MCP over SLIM **(December flavor 1 of 3 — the lead deliverable since [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md))** | Jean | `ioc-scaling-enforcement-proxy-02j.1` | `02j.4`, `02j.5` — `02j.3` closed 2026-09-07 (native Rust, ADR 0027) |

## Project Hygiene

Open hygiene remains in the Beads graph: ownership metadata (`1jo`), AGENTS/CLAUDE alignment
(`8er`), stale critical-path wording (`c8w`), and the architecture band-count mismatch (`qj3`).
The earlier sync, hooks, and consistency-check items are closed — see *Resolved* below.

## Unscheduled On 2026-08-31

Tracing left the December prototype entirely — the contract spec included — so its tasks are no longer
next work. Kept here rather than deleted, per *retire, don't delete*, because they were dated
commitments until 2026-08-31
([ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)).

| Pri | Task | Owner | Beads ID | Was due | Now |
|---|---|---|---|---|---|
| ~~P1~~ | ~~Specify the CF Tracing contract (`ioc.cf.tracing.v1`)~~ | Rafael | `ioc-scaling-enforcement-proxy-3dz.2` | 2026-10-02 | **Unscheduled — but already written.** *Corrected 2026-08-31:* the proto is specified with generated Go and Python stubs on the unmerged branch `feat/cf-tracing-contract` (Rafael, 2026-08-25), so this is **done-not-merged** rather than outstanding work, and the earlier note calling it "the cheap half of the workstream" understated it. It went unscheduled with the rest by explicit decision. Dependency `P2` is undated: what is owed to CF is a decision about a contract we **have** — merge and hand it over, or hold it with the workstream — not one we lack. CF planned against October either way. |
| ~~P1~~ | ~~Black-box trace propagation into CF ingestion~~ *(M3)* | Jean | `ioc-scaling-enforcement-proxy-9xf.1` | 2026-10-16 | **Unscheduled.** Entirely tracing, so it goes; its sibling `9xf.2` (operator discovery + sidecar injection) is **mediation** and keeps 2026-10-16. Whether **M3** survives as a label is the schedule owner's call. |
| ~~P1~~ | ~~White-box OpenTelemetry SDK trace path~~ *(M5)* | Rafael | `ioc-scaling-enforcement-proxy-3dz.1` | 2026-11-20 | **Unscheduled.** **M5** loses its date; its description still reads "MILESTONE M5 (Nov 2026)", which is now wrong. `-4hf` (where the OTel-to-`TraceItem` mapping lives) keeps its question and loses its urgency. |

**What replaced them as December's evidence:** the audit record. `-06w.1` (AuditRecord v1) remains
an undated ready P1 under the dated `06w` epic, because with nothing emitted to CF ingestion it is
the only thing standing between a demonstrated `block` and an unfalsifiable claim.

## Resolved

| Pri | Task | Owner | Beads ID | Outcome |
|---|---|---|---|---|
| P1 | DECISION: name the per-flavor component and the SLIM one | Jean | `ioc-scaling-enforcement-proxy-k1t` | Closed 2026-08-31 — [ADR 0021](decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md): the **mediation adapter** is the only per-flavor component; the SLIM one is the **AgentBridge**. "SLIM mediation endpoint" retired in place. Gives `8pu` its structural statement. |
| P1 | DECISION: an optional containment layer beside the AgentBridge | Jean | `ioc-scaling-enforcement-proxy-48o` | Closed 2026-08-31 — [ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md): off by default, AGNTCY SHADI's `shadi_sandbox` as first implementation, **contains but does not mediate** so [ADR 0019](decisions/0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md)'s coverage claim is unchanged. Work is `02j.7`; dependency `P10`. |
| P1 | DECISION: which flavor leads December | Jean | `ioc-scaling-enforcement-proxy-sef` | Closed 2026-08-31 — [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md): the **AgentBridge is the default flavor** and December's lead deliverable; Kubernetes remains the primary production substrate. Three flavors and 2026-12-15 unchanged. Escalated `8gt` onto the lead deliverable; the contemporaneous M1 scheduling concern is retained historically in `0w8`, while `qmp.1` itself closed on 2026-09-09. |
| P1 | Bootstrap backend Go module & Envoy L7 filter skeleton | Jean | `ioc-scaling-enforcement-proxy-qmp.1` | Closed 2026-09-09 — the Go Envoy prototype and mediation foundation are implemented and retained as the supported path under ADR 0030; future Rust Proxy-Wasm mediation is a separate feasibility item. |
| P1 | DECISION: does the AgentBridge need a sandbox, or does SLIM alone suffice? | Jean | `ioc-scaling-enforcement-proxy-9a2` | Closed 2026-09-02 — [ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md): **SLIM alone suffices**, verified against `agntcy/slim` shipped source, so the containment layer stays **optional and off by default**. Four corrections fell out: ADR 0010’s moderator quotation no longer resolves to any AGNTCY source and the shipped implementation contradicts its non-participation reading (corrected in 0010 in place); the flavor’s non-bypassability is **contingent** (`t5u`); AGNTCY’s own Channel Manager is plaintext-capable by default, narrowing `02j.4`; and containment also narrows the ungoverned-SLIM-node reach. *Row added 2026-09-04.* |
| P2 | DECISION: mediate inside AGNTCY’s `agentbridge` as a second AgentBridge mode? | Jean | `ioc-scaling-enforcement-proxy-gql` | Closed 2026-09-02 — [ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md): recorded as the **Hosted AgentBridge**, a second **mode** of the existing flavor — so ADR 0007’s six-flavor set, every “implemented six times” count and ADR 0021’s three named adapters all stay correct. Arrival gains a third value, *hosted*. After December, gated on `P11` (`02j.8`). It does not terminate MLS, so `02j.4`’s confidentiality trade does not arise; but it is cooperative, so non-bypassability drops to none-by-design — which is why **ADR 0023’s default-flavor claim refers to the relay**. Distinct from ADR 0010’s rejected data-plane hook, which sat *below* MLS. *Row added 2026-09-04.* |
| P2 | GitHub Action: sync Beads issues to GitHub Issues | Rafael | `ioc-scaling-enforcement-proxy-5uh` | Closed — curated Beads→GitHub workflow, sync helper, and link reconciliation implemented and validated. |
| P3 | Install Beads git hooks so `.beads/issues.jsonl` is refreshed automatically | Rafael | `ioc-scaling-enforcement-proxy-11l` | Closed — `scripts/install-beads-hooks.sh` plus the versioned `.beads-hooks/` chain, verified from a fresh bootstrap. |
| P3 | Add docs/Beads consistency checks once implementation begins | Rafael | `ioc-scaling-enforcement-proxy-our` | Closed — the **Docs and Beads consistency** workflow now validates JSONL shape, generated-doc markers, links/anchors, and the TOME heading contracts. |
