# Dependencies

<!-- kind: source+generated · source of truth: this file for project edges; Beads for roadmap/issue edges -->

What this T3 depends on, what depends on it, and where each relationship stands.

This file owns **project-level** relationships: T3-to-T3, T3-to-Area, T3-to-BHAG, and named
consumer dependencies. Roadmap and feature dependency graphs live in Beads and should be generated
from `.beads/issues.jsonl`; do not duplicate them by hand here.

**Language update — 2026-09-10:** ADR 0030 supersedes the native-Rust placement described in older
dependency notes. The AgentBridge uses Go and the SLIM bindings; Rust-only integration-cost claims
are historical rather than current dependencies.

## Relationship taxonomy

Every edge below uses one of these relations:

| Relation | Meaning |
|---|---|
| `blocks` | A cannot progress until B is done |
| `depends on` | A needs B's output or contract, but can progress in parallel on stubs |
| `supersedes` | A replaces B; B is retired |
| `duplicates` | A and B describe the same work |
| `contradicts` | A and B make incompatible claims; one must give |
| `relates to` | A and B share context but neither gates the other |
| `part of` | A is a component of B (T3 → Area → BHAG) |

## Dependency graph

```mermaid
flowchart LR
  classDef ours fill:#02C8FF,stroke:#333,color:#000
  classDef peer fill:#D6D6D6,stroke:#333,color:#000
  classDef consumer fill:#FF9000,stroke:#333,color:#000
  classDef external fill:#FFFFFF,stroke:#333,stroke-dasharray: 4 3,color:#000

  EP["Enforcement Proxy T3"]:::ours

  L9["L9 T3<br/>message semantics"]:::peer
  CF["CF T3<br/>trace ingestion,<br/>trajectories, decisions"]:::peer
  LAB["MAS-Lab / Mycelium<br/>validation envs"]:::peer
  SLIM["AGNTCY SLIM<br/>external — protocol, bindings,<br/>controller, channel manager"]:::external
  SHADI["AGNTCY SHADI<br/>external, OPTIONAL — shadi_sandbox<br/>egress allow-list + exit gate"]:::external
  ABR["AGNTCY SHADI agentbridge<br/>external, AFTER DECEMBER — a published<br/>RequestHandler/AgentExecutor seam"]:::external

  CASA["CASA CE"]:::consumer
  DET["Detective Investigations<br/>enforcement layer"]:::consumer
  SEC["Security Detections CE"]:::consumer

  AREA["Area: Cognition Fabric for Scaling"]
  BHAG["BHAG: Internet of Cognition"]

  L9 -->|depends on: L9 message schema| EP
  CF -->|depends on: Enforcement contract ioc.cf.enforcement.v1| EP
  CF -->|depends on: Tracing contract ioc.cf.tracing.v1| EP
  LAB -->|relates to: validation target| EP
  SLIM -->|depends on: SLIM transport & control plane| EP
  SHADI -.->|optional: containment layer only| EP
  ABR -.->|after December: Hosted AgentBridge mode only| EP

  EP -->|blocks: Enforcing tier| CASA
  EP -->|blocks: Enforcing tier| DET
  EP -->|relates to: Analytics tier only| SEC

  EP -->|part of| AREA
  AREA -->|part of| BHAG
```

Read the arrows as *"the tail is needed by / affects the head."* The two `blocks` edges out of the
proxy are the reason this T3 is on the critical path: **CASA and the Detective Investigations
enforcement layer cannot act on a MAS until the proxy is in-path.**

**CF is our only fabric counterparty.** Since
[ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md), both outbound
contracts — Enforcement (`ioc.cf.enforcement.v1`) and Tracing (`ioc.cf.tracing.v1`) — terminate at CF, so the
former `depends on OXP` edge is retired. **OXP is no longer a dependency of this T3.** It remains a
peer T3 in the Area with no direct interface to us.

## Project-level dependencies

| # | Relation | Owner (their side) | Owner (ours) | Target date | Progress |
|---|---|---|---|---|---|
| P1 | **Enforcement Proxy `depends on` L9** for message and interaction semantics | L9 main protocol & CEs T3 | **Corentin** | Ongoing | **At risk** — L9 schema still evolving; we mediate without owning it, so churn hits our submit contract |
| P2 | **Enforcement Proxy `depends on` CF** for **trace ingestion** — the Tracing contract `ioc.cf.tracing.v1` ([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)) | CF T3 | Jean | **Undated** | **Written but unmerged; no longer dated.** Was Oct 2026. **Correction 2026-08-31:** this cell read *"Not started — contract not yet written (`-3dz.2`)"* and that was already stale. `ioc.cf.tracing.v1` **is specified** — a 159-line `tracing.proto` with the `Tracing` service (`Ingest` streaming to an `IngestAck`, plus `GetInfo`), a full `TraceItem`, an explicit privacy boundary, and generated Go and Python stubs — on the unmerged branch `feat/cf-tracing-contract` (Rafael, 2026-08-25), which also rewrites [`specs/tracing-contract.md`](specs/tracing-contract.md) as a pointer-spec over it. So `-3dz.2` is **done-not-merged**, not outstanding. On 2026-08-31 [ADR 0024](decisions/0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) took the **whole tracing workstream out of December, the spec included** — so this edge goes undated and December carries one CF contract (`P3`) rather than two. *That ADR's Context quotes the superseded "not yet written" wording; it is left unedited as a point-in-time record, and this cell is the current fact.* **What is actually owed to CF:** not a contract we lack, but a decision about a contract we have — whether to merge and hand it over, or hold it with the rest of the workstream. CF planned against an October date, so either way it is a conversation and not a silence. The dependency itself is untouched — ADR 0009's destination claim stands, `ioc.cf.tracing.v1` remains architecture of record, and this is *deferred, not dropped*. Replaces the retired OXP edge |
| P3 | **Enforcement Proxy `depends on` CF** for the **Enforcement contract** `ioc.cf.enforcement.v1` — submit a mediated item by reference, receive a `Disposition` ([ADR 0011](decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md), [ADR 0014](decisions/0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md)) | CF T3 | Jean | Sep 2026 | **Published by CF, and we already call it.** **Correction 2026-09-04:** this cell read *"**In negotiation** — the shape was agreed with the CF team lead on 2026-08-12 (reference-only, blocking, proto), but the contract is **unwritten** (`-2my.1`)"* and that was stale by two weeks. `ioc.cf.enforcement.v1` **ships** as `api/proto/enforcement/v1/enforcement.proto` in **`github.com/cisco-eti/ioc-scale-cfn-svc`**, pinned in `backend/go.mod` at `v0.0.0-20260821165918-6226f5cb3017` (**2026-08-21**), with `service Enforcement { rpc GetDisposition }`, the reference-only payload, `map<string,string> extra`, and `ACTION_ALLOW/BLOCK/MODIFY/INJECT`. `backend/pkg/cfenforcement/client.go` calls it and `backend/internal/core/enforcement` narrows it to `allow`/`block`; `make build` and `make test` pass. Because we **consume CF's module rather than committing the proto**, no `ioc.cf.*` file appears in this tree — which is how a shipped contract went on reading as unwritten in eleven beads and four docs. **What this changes:** `-2my.5` (named-but-forbidden `MODIFY`/`INJECT`) **landed exactly as proposed**; the `extra` envelope's *form* landed while its **key registry** did not — and that registry is **ours alone to write, blocked by nobody**; `-4t7` becomes *"`GetInfo` does not exist on CF's service — do we ask for one?"*; and `-2ex` (`workspace_id`), `-2my.3` (`mediation_item_id`), the **deciding CE's identity** and `-02j.5` (transport discriminator + SLIM addressing) are all **absent from a published `v1`** — a change request against a shipped artifact, not a drafting question. `-2my.4` (ingestion ordering) and `-2my.6` (the timeout) are server-side behaviour and a number, so neither was ever a proto field. **Still the critical path, but for a different reason** — it gates the Envoy filter skeleton (`-qmp.1`), the apply path (`-qmp.2`), SLIM addressing (`-02j.5`) and the SDK (`-ifh.1`), and since the contract is implemented six times, amending `v1` *after* adapters are written against it is the sixfold rework the old cell warned about for drafting. Since 2026-08-14 it gates one more December flavor than it did: SLIM moved into the December prototype ([ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md)), so `-02j.5` is now December work rather than January work. **Settled 2026-08-24:** CF confirmed it owns CE orchestration — selection, invocation, sequencing and aggregation are CFN's, so [ADR 0015](decisions/0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) is no longer provisional and `-4mm` is closed |
| P4 | **CASA `blocks on` Enforcement Proxy** — needs the Enforcing tier to act rather than report | CASA CE T3 | Jean | Dec 2026 | **Not started** — target: CASA exercising **block** in the Dec prototype. Re-targeted 2026-08-12 by [ADR 0013](decisions/0013-allow-block-first-modify-and-inject-deferred.md); the earlier target read "block/modify/inject" and returns when the deferral is lifted (see the charter's *Retired targets*) |
| P5 | **Detective Investigations `blocks on` Enforcement Proxy** — its enforcement layer is defined against the Enforcing CF APIs | Detective Active Investigations CE T3 | Jean | Dec 2026 | **Not started** |
| P6 | **Security Detections `relates to` Enforcement Proxy** — consumes the Analytics tier only, so it is not gated on us; our trace propagation improves its input | Security Detections CE T3 | Rafael | — | **Not started** |
| P7 | **Enforcement Proxy `relates to` MAS-Lab and Mycelium** as validation environments | MAS-Lab T3 / Mycelium T3 | Jean | — | **Open** — target environment undecided (`-40p`) |
| P8 | **Enforcement Proxy `part of` Cognition Fabric for Scaling**, which is `part of` the IoC BHAG | Area Context Leads | Jean | — | **Done** — positioning settled in [ADR 0005](decisions/0005-enforcement-node-of-the-ioc-cognition-fabric.md) |
| P9 | **Enforcement Proxy `depends on` AGNTCY SLIM** — the protocol, its language bindings, and the controller and channel-manager APIs that the AgentBridge uses for admission control ([ADR 0010](decisions/0010-slim-mediation-endpoint-flavor.md)) | AGNTCY (Linux Foundation) — **external, not an IoC T3** | Jean | Dec 2026 | **Not started — and now on the December critical path.** The SLIM flavor moved from 2027-01-29 into the **December prototype** on 2026-08-14 ([ADR 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md), `-02j`). The earlier January date "bought engagement lead time but did not create it"; December does not buy it either, and **no engagement has been opened**. An external counterparty on no shared roadmap, with the narrowed December bar (point-to-point and SLIMRPC) resting on its controller and channel-manager APIs, makes this **the most likely single cause of a December slip**. Two things to establish first, both now December blockers: which runtime hosts the mediator (`-02j.3`), and security review of terminating MLS at the enforcement domain (`-02j.4`). *`-02j.3` closed 2026-09-07 — **native Rust**, [ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md) — so read this as **one** thing to establish first. It changes this edge in one way worth noting: a native consumer of `agntcy/slim`'s crates tracks the Rust API surface directly rather than a generated binding's translation of it, which makes the notice channel below **more** valuable, not less.* **Escalated again 2026-08-31** by [ADR 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md): the AgentBridge is now the **default flavor and December's lead deliverable**, so this row no longer gates the third of three flavors but the first. `-8gt`'s own escalation rule — re-defer SLIM to January if no engagement is open by `-02j.4`'s date — would now defer the default flavor, and the fallback is a December that leads with Envoy after the documents say it leads with SLIM. **Re-characterised 2026-09-02** by [ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md), which verified the flavor's premise against SLIM's shipped source: **the December bar needs no AGNTCY code.** Every primitive the relay mode requires already ships — many sessions per app, endpoint-held MLS keys, the moderator role, the bindings — and AGNTCY's own `slim-mcp-proxy` is a working precedent for terminate-and-relay. So this was never a joint build, and the edge is **three answers plus a notice channel**: (1) did the #1550/#1554 controller subscription ACL ship, and where? It is closed as `completed` but was not locatable, and our *non-bypassability* rating rests on it (`-t5u`). (2) Can the controller steer an **already-registered** name through the proxy, or must the caller's destination value be repointed? This decides whether the flavor is genuinely zero-caller-config, which is what the charter's *"deployment change, no application change"* claim rests on. (3) Which is normative on MLS — the shipped `Option<MlsSettings>` or the IETF draft's *"a producer MUST belong to an MLS group"*? **The notice channel is the part with no substitute**: AGNTCY's documentation was rewritten underneath one of our own ADR citations and nothing told us (ADR 0010's moderator quote, corrected in place by 0025). The risk to state is no longer *"AGNTCY may have to build our prerequisite"* — it is *"we are on the critical path of an external component with no notice channel and one unverified security claim."* The re-defer rule is unchanged |
| P10 | **Enforcement Proxy *optionally* `depends on` AGNTCY SHADI** — `shadi_sandbox` as the first implementation of the **containment layer** ([ADR 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)) | AGNTCY (Linux Foundation) — **external, and the same counterparty as P9** | Jean | — | **Not started, and deliberately off the critical path.** This adds dependency *surface* to an existing relationship rather than opening a second external one, so it folds into the `-8gt` engagement rather than needing its own. **The optionality is the mitigation:** the containment layer is off by default and no December bar rests on it, so a stalled SHADI conversation costs an option, not the flavor — exactly the property P9 lacks. Scope is narrow by decision: the sandbox and the exit gate only, **not** SHADI's secrets layer, encrypted memory, or gated secret delivery. Tracked as `-02j.7`. **Optionality verified 2026-09-02** by [ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md) — a first-class SLIM application mediates with SLIM alone, so *"off by default"* is correct rather than merely conservative and this edge stays genuinely optional. Two amendments from the same day: the layer also narrows the *ungoverned SLIM node* reach (an argument to deploy it, not a coverage claim), and it is **required rather than optional in the Hosted AgentBridge mode** — SHADI's `agentbridge` refuses to start outside a SHADI sandbox, so that is the counterparty's constraint and not an enforcement need of ours ([ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)). **Cheaper since 2026-09-07** ([ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md), [ADR 0028](decisions/0028-rust-is-the-data-plane-language.md)): with the whole data path in Rust, `shadi_sandbox` — a Rust library — is hosted **in-process** rather than reached out-of-process through `shadictl`. The optionality, the scope and `-02j.7`'s 2027-01-29 date are unchanged; what changed is the integration cost, not the commitment |
| P11 | **Enforcement Proxy *optionally* `depends on` AGNTCY SHADI's `agentbridge`** — a published `RequestHandler` / `AgentExecutor` extension point, so the mediation core can run in-process as the **Hosted AgentBridge** mode ([ADR 0026](decisions/0026-the-agentbridge-has-two-mediation-modes.md)) | AGNTCY (Linux Foundation) — **external, and the third edge onto the same counterparty as P9 and P10** | Jean | — | **Not started, undated, and off the critical path by construction.** Unlike P9 and P10 — where [ADR 0025](decisions/0025-the-agentbridge-mediates-with-slim-alone.md) verified that everything we need already ships — this edge is a **feature request**: `AgentBridgeRequestHandler` exists (`crates/agentbridge_cli/src/commands/register.rs:261`) but is a private struct in a binary crate, there is no interceptor or middleware chain in `agentbridge`, and SLIM's own `MessageHandler` layer stack has no registration API. Implementing `a2a-rs`'s `RequestHandler` ourselves would not be *extending* `agentbridge` — it would be replacing it. **One input improved on 2026-09-07** ([ADR 0027](decisions/0027-the-agentbridge-runs-natively-in-rust.md), [ADR 0028](decisions/0028-rust-is-the-data-plane-language.md)): with the mediation core native to Rust, a published seam could link the core into AGNTCY's Rust process **directly**, where a Go core could not have been. That lowers the cost of taking the option if it is ever offered; it does nothing about whether it is offered, which is the whole of this row's risk. **The optionality is again the mitigation:** December carries the relay mode only, so a stalled conversation costs a **mode**, not a flavor. Folds into the `-8gt` engagement rather than opening a fourth relationship. Tracked as `-02j.8`, due 2027-01-29. Separately, and *offered* rather than requested: making SLIM's `MessageHandler` stack extensible is a candidate upstream PR, not a dependency |

*Owner (ours)* is the person who carries the relationship, not just the code —
see [`team-assignments.md`](team-assignments.md). The header previously declared a `Dependency`
column that no row filled; it is replaced by `Owner (ours)`.

**P9, P10 and P11 are different in kind from every other row**, and P9 is worth reading twice. It is the project's first
dependency on a component **outside the IoC portfolio**: there is no sibling T3 to negotiate with,
no shared roadmap, and no ability to have a contract changed for our convenience. It is also **not a
fabric contract** — SLIM is a transport we mediate, not a counterparty we call. The invariant below
is untouched: still two outbound contracts, both to CF, and nothing inbound but the `Disposition`
and the `IngestAck`.

One piece of prior art before this edge is committed to. CAIPE
(`cisco-eti/ai-platform-engineering-mirror`) adopted `agntcy-app-sdk` to reach SLIM and later removed
it under a commit titled *"security: remove agntcy slim sdk usage"*. Read accurately, that commit
names no vulnerability, bundles unrelated CodeQL fixes, and mostly shrinks transitive lockfiles
across ten agents — it reads as **dependency-surface reduction, not a SLIM defect**, and what was
dropped was the fat `agntcy-app-sdk` wrapper rather than `slim-bindings` or the protocol. It is still
the closest thing to organizational experience with this dependency, and someone should confirm that
reading with its author before P9 is treated as settled.

## Retired dependencies

| # | Former dependency | Retired | Why |
|---|---|---|---|
| P2 *(old)* | **Enforcement Proxy `depends on` OXP** for trace ingest and trajectory reconstruction | 2026-07-29 | `supersedes` — [ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md) moved trace ingestion to the CF Tracing contract (`ioc.cf.tracing.v1`). CF now owns ingestion *and* trajectory reconstruction, so this T3 has no direct OXP interface. Replaced by the current P2. |
| P3 *(old)* | **Enforcement Proxy `depends on` CF** for the Cognition Store contract (`Publish` / `Retrieve/Notify`) | 2026-07-30 | The proxy has **no fabric read path**: `specs/architecture.pptx` puts `Publish` / `Retrieve-Notify` on the **Cognition Engines**, and gives the proxy only its two outbound contracts. We never dial the Store, so there is no contract for us to negotiate. Closed `-ezb`. |

OXP is still a **peer T3 in the Area** — see
[`team-assignments.md`](team-assignments.md) — just not a dependency. Anything we once expected to
negotiate with OXP is now negotiated with CF.

Retiring the **old P3** removed the proxy's last inbound edge (the number is reused above by the Enforcement-contract dependency, which is outbound like every other contract we hold). **The only things that flow toward us are the
`Disposition` and the `IngestAck`** — both replies on contracts we initiate.

## Roadmap and Feature Dependencies

Issue-to-issue edges live in Beads and are the authoritative source:

```bash
bd ready                 # issues with no unmet blockers — the live build order
bd show <id>             # one issue's dependencies and dependents
bd list --status=open    # everything open, including the epics
```

`.beads/issues.jsonl` carries the same graph for consumers without the CLI: each row's
`dependencies` array gives `depends_on_id` plus a `type` of `blocks`, `parent-child`, `related`,
or `supersedes`.

Generate roadmap-level dependency views from open epics and their `blocks` / `supersedes`
dependencies. Generate feature-level dependency views from task rows. The dependencies to preserve in
prose are the **two contract bottlenecks**: every data path implements the same submit /
`Disposition` contract (`ioc.cf.enforcement.v1`) *and* the same trace-emit contract (`ioc.cf.tracing.v1`), so
both are sixfold rework if specified late — one per deployment flavor.

## Open Questions

Open questions are generated from Beads discussion rows and summarized in
[`discussions.md`](discussions.md). Dependency-relevant topics today: how white-box OTel spans map
onto `ioc.cf.tracing.v1` (`ioc-scaling-enforcement-proxy-4hf`), the latency budget
(`ioc-scaling-enforcement-proxy-j5d`, `ioc-scaling-enforcement-proxy-bpj`), and the first
Enforcing-tier consumer (`ioc-scaling-enforcement-proxy-pon`).

Two former topics closed on 2026-07-30 against `specs/architecture.pptx`: which CF surface exposes
the Cognition Store (`-ezb`) and where trajectory context enters the enforcement path (`-m5z`).
Neither is ours — CF attaches trajectory context server-side and the CEs read the Store.
