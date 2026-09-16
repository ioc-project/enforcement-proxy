# Decisions (ADRs)

Tracked architecture decisions — the "why" behind the project's direction. Each decision is
a short, numbered Markdown file (a lightweight ADR). Superseding decisions reference the
ones they replace rather than editing history.

## How decisions are tracked

- One file per decision, numbered `NNNN-title.md`, with **Status**, **Context**,
  **Decision**, and **Consequences**.
- Active work and the discussion trail live in **Beads** (`bd`); an accepted decision is
  distilled here.
- Topics still **under discussion** live in [`../discussions.md`](../discussions.md) and are
  tracked as Beads issues labeled `discussion` until resolved into an ADR.
- The combined pending-and-decided view is [`../decision-log.md`](../decision-log.md).

## Index

| # | Decision | Status |
|---|----------|--------|
| [0001](0001-mediation-and-disposition-at-the-mas-boundary.md) | The proxy mediates L9 conversations and tool calling and applies a `Disposition` | Accepted (amended in place 2026-07-29; fast-path question settled by [0012](0012-the-proxy-only-applies-it-never-decides-locally.md), scope re-targeted by [0013](0013-allow-block-first-modify-and-inject-deferred.md), naming by [0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md), latency framing amended by [0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) 2026-08-14) |
| [0002](0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) | eBPF and Envoy filters are the black-box trace-propagation path to OXP | **Superseded by [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)** (2026-07-29) |
| [0003](0003-traceparent-propagation-in-scope.md) | W3C `traceparent` propagation is in scope | Accepted (amended 2026-07-29 and 2026-07-30) |
| [0004](0004-cognition-engine-is-an-out-of-process-grpc-service.md) | The Cognition Engine is an out-of-process gRPC service reached through the Enforcing tier | Accepted — naming superseded by [0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md), chain orchestration and CE fail-mode by [0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) (2026-08-13) |
| [0005](0005-enforcement-node-of-the-ioc-cognition-fabric.md) | The proxy is the Enforcement node of the IoC Cognition Fabric (L9 + OXP core) | Accepted (amended 2026-07-29) |
| [0006](0006-initial-project-structure.md) | Initial project structure mirrors the legacy layout as a README-first skeleton | Accepted |
| [0007](0007-deployment-flavors.md) | Six deployment flavors — sidecar+Envoy, eBPF, Cilium, container supervisor, interceptor SDK, SLIM mediation endpoint — one `Disposition` contract | Accepted (rewritten in place 2026-07-30) · re-targeted, amended or clarified by [0010](0010-slim-mediation-endpoint-flavor.md), [0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md), [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) (December carries three; the six-flavor set is unchanged), [0017](0017-the-container-supervisor-mediates-transparently-only.md) (supervisor is transparent-only), [0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) (no privileged eBPF loader), [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) (the per-flavor component is the **mediation adapter**; the SLIM one is the **AgentBridge**), [0023](0023-the-agentbridge-is-the-default-flavor.md) (the **AgentBridge** is the default flavor) and [0025](0025-the-agentbridge-mediates-with-slim-alone.md) (its non-bypassability is **contingent**) · **Adapter accounting** clarified 2026-09-04: five adapter slots for six flavors — **eBPF has none** · **Data-plane language settled** 2026-09-10 by [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md) — **Go** for the core and named adapters; the six-flavor set is unchanged |
| [0008](0008-white-box-and-black-box-operating-models.md) | White-box (OTel SDK) and black-box (Envoy + Wasm propagation) operating models are both supported | Accepted (amended 2026-07-29 by [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)) · **black-box mechanism amended** 2026-08-28 by [0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) — Envoy + Wasm, not eBPF · **made unobservable in December** 2026-08-31 by [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) — the two models differ only in who produces the trace, and tracing left December, so the prototype cannot show a difference. Black-box *mediation* still ships |
| [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md) | Traces are ingested through the CF Tracing contract (`ioc.cf.tracing.v1`), not sent to OXP | Accepted — supersedes 0002 (consequences amended 2026-07-30) |
| [0010](0010-slim-mediation-endpoint-flavor.md) | SLIM is mediated by a terminating endpoint, not by network interception | Accepted · the mediation argument is untouched throughout; **everything else about this flavor moved.** Re-targeted to December, narrowed to point-to-point/SLIMRPC, by [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) · **renamed** to the **AgentBridge** by [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) · **coverage boundary** set by [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) (agent-to-LLM HTTPS is outside it) · **made the default flavor** by [0023](0023-the-agentbridge-is-the-default-flavor.md) · optional **containment layer** added by [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) · **premise verified and moderator quote corrected in place** by [0025](0025-the-agentbridge-mediates-with-slim-alone.md), which also made non-bypassability **contingent** (`-t5u`) · **two mediation modes** by [0026](0026-the-agentbridge-has-two-mediation-modes.md) · **the runtime is Go** by [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md), superseding [0027](0027-the-agentbridge-runs-natively-in-rust.md) |
| [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) | The Enforcement submit is reference-only, blocking, and proto-first | Accepted — 2026-08-12, agreed with CF · **naming superseded** 2026-08-13 by [0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) · **CF published `ioc.cf.enforcement.v1` on 2026-08-21** and it is vendored and called: the reference-only, blocking, proto-first shape **shipped**, and `MODIFY`/`INJECT` shipped as named-but-forbidden enum values. Four fields we asked for are **absent** from that `v1` — `workspace_id`, an item-level key, the deciding CE's identity, and the transport discriminator (see [`../specs/enforcement-contract.md`](../specs/enforcement-contract.md)) |
| [0012](0012-the-proxy-only-applies-it-never-decides-locally.md) | The proxy only applies; it never decides locally | Accepted — 2026-08-12, resolves disagreement `x3h`; latency framing amended by [0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) 2026-08-14 |
| [0013](0013-allow-block-first-modify-and-inject-deferred.md) | `allow` and `block` first; `modify` and `inject` are deferred, not dropped | Accepted — 2026-08-12, re-targets 0001 and the charter |
| [0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) | The Enforcement contract is named for CF, not the Cognition Engine — `ioc.ce.v1` → `ioc.cf.enforcement.v1`, `Evaluate` → `GetDisposition` | Accepted — 2026-08-13, supersedes the naming in 0004, 0005, 0009, 0011 |
| [0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) | CF orchestrates the Cognition Engine chain, not the proxy | Accepted — 2026-08-13, supersedes 0004 on orchestration, amends the latency framing in 0001 and 0012 (2026-08-14); **confirmed by CF 2026-08-24** (`-4mm` closed) |
| [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) | December carries three flavors — sidecar+Envoy, container supervisor, SLIM — plus the eBPF trace path; Cilium holds January, the interceptor SDK unscheduled | Accepted — 2026-08-14, re-targets the flavor sequencing in the charter, roadmap and architecture; settles `-98p` · **Amended** 2026-08-28 by [0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) (the eBPF trace path leaves December) and [0017](0017-the-container-supervisor-mediates-transparently-only.md) (the supervisor's one interception mode is transparent) |
| [0017](0017-the-container-supervisor-mediates-transparently-only.md) | The container supervisor mediates transparently only — the delegated env-var mode does not ship | Accepted — 2026-08-28, settles the question 0007 left open; closes `-df5.1` |
| [0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) | The proxy ships no privileged eBPF loader, and the eBPF trace path leaves December | Accepted — 2026-08-28, amends 0016; closes `-15c.2`, re-targets `-15c.1` and `-9xf.1` |
| [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) | Agent-to-LLM HTTP(S) is outside the SLIM flavor's coverage boundary | Accepted — 2026-08-28, draws a coverage boundary around 0010; closes `-02j.6` |
| [0020](0020-fail-closed-is-the-default-posture.md) | Fail-closed is the default posture when no `Disposition` arrives | Accepted — 2026-08-28, completes 0012; settles the posture value carried on `-2my.1` · **implemented 2026-09-08:** explicit `fail_open`/default `fail_closed`, audited CF-error trigger, and local `403` in the closed posture |
| [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) | The mediation adapter is the only per-flavor component, and the SLIM one is the **AgentBridge** | Accepted — 2026-08-31, names the component set 0007 never named and retires "SLIM mediation endpoint" in place in 0010; gives `-8pu` its statement; closes `-k1t` · **the named adapters use Go** under [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md); the count stays three |
| [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) | An optional containment layer beside the AgentBridge, with AGNTCY SHADI as its first implementation — it **contains, it does not mediate** | Accepted — 2026-08-31, adds an optional component and not a flavor; leaves 0019's coverage claim intact; closes `-48o` |
| [0023](0023-the-agentbridge-is-the-default-flavor.md) | The AgentBridge is the default flavor and December's lead deliverable | Accepted — 2026-08-31, re-targets the flavor sequencing in 0016 and retires "sidecar + Envoy is the default" in 0007 and 0005; December still carries three flavors and the date does not move; closes `-sef` |
| [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) | **Tracing leaves December** — contract spec included — and the **audit record is the December evidence surface** | Accepted — 2026-08-31, re-targets the December scope in 0016/0023 and completes the direction 0018 started; makes 0008's operating-model distinction unobservable in December; leaves 0009's destination claim and 0003's obligations intact but undated; retires the *Trace completeness in CF* KPI |
| [0025](0025-the-agentbridge-mediates-with-slim-alone.md) | The AgentBridge mediates with **SLIM alone**, and containment stays **optional** | Accepted — 2026-09-02, confirms 0010's mediation argument against SLIM's shipped source and 0022's optionality with evidence; corrects 0010's moderator quote in place and downgrades the non-bypassability assertion to a contingency; closes `-9a2`, files `-t5u`, feeds `-02j.4` and `-8gt` |
| [0026](0026-the-agentbridge-has-two-mediation-modes.md) | The AgentBridge has **two mediation modes** — the **relay** ships in December, the **Hosted AgentBridge** comes after | Accepted — 2026-09-02, adds a mode and not a flavor, so the six-flavor set and every "six times" count stay correct and 0021's three adapters stay three; adds dependency `P11` on AGNTCY publishing an extension point it does not publish today; closes `-gql`, files `-02j.8` |
| [0027](0027-the-agentbridge-runs-natively-in-rust.md) | The **AgentBridge runs natively in Rust** | **Superseded by [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)** on the runtime and data-plane-language boundary (2026-09-10); kept as the record of the native-Rust option and its costs |
| [0028](0028-rust-is-the-data-plane-language.md) | **Rust is the data-plane language; Go is the control plane and the BFF** | **Superseded by [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md)** on the data-plane language boundary (2026-09-10); [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md) remains accepted |
| [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md) | The **audit journal is an RPC** to `ioc-proxy-controller`, not a shared database | Accepted — 2026-09-07; retained unchanged by [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md); makes `ioc.proxy.v1` write-capable and keeps `ioc-proxy-controller` the single owner of the audit schema; removes two live-path database round trips (`-bpj`); shapes `-06w.1`; **mTLS workload identity plus controller URI-SAN authorization implemented 2026-09-11**; **touches neither CF contract** |
| [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md) | **Go is the data-plane language; Rust is an Envoy-hosted extension** | Accepted — 2026-09-10; supersedes [0027](0027-the-agentbridge-runs-natively-in-rust.md) and [0028](0028-rust-is-the-data-plane-language.md) on language placement; retains the Go Envoy adapter and limits Rust to Proxy-Wasm extensions until a separate feasibility spike and decision establish mediation equivalence; keeps [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md) unchanged |
| [0031](0031-slim-addressing-travels-as-registered-extra-keys.md) | **SLIM addressing travels as registered `extra` keys**, not as typed fields | Accepted — 2026-09-15; settles `-02j.5` on route (a) and completes the registry half of `-2my.7`, which shipped as a map without its governance; amends [0010](0010-slim-mediation-endpoint-flavor.md) on **how** the transport discriminator travels; leaves [0011](0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md) intact — addressing is not content, and `extra` is not a loophole in it; unblocks `-02j.1` and removes one of `-2my.1`'s nine blockers; route (b), first-class typed fields, becomes a **change request** against CF's published `v1` rather than a blocker |
| [0032](0032-the-reference-demo-is-a-purpose-built-slim-mas.md) | **The reference demo is a purpose-built SLIM MAS** mediated by the AgentBridge relay | Accepted — 2026-09-15; gives [0023](0023-the-agentbridge-is-the-default-flavor.md)'s re-pointed scenario a concrete shape and follows [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) on evidence; turns the coverage constraints in [0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md), [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) and [0025](0025-the-agentbridge-mediates-with-slim-alone.md) into **narrative obligations**; rejects CoffeeAGNTCY Corto on an unverified transport question and a stub CF outright; answers the **scenario** third of `-are` and leaves its venue and design-partner thirds open; the scenario itself is [`../demos/scenario_oct_20.md`](../demos/scenario_oct_20.md). **Implementation not scheduled** |
| [0033](0033-cfn-enforcement-contract-v1.md) | **Enforcement Proxy owns the v1 CFN contract** | Accepted — 2026-09-14; consolidates the proxy-owned `ioc.cf.enforcement.v1` boundary, `GetDisposition`/`GetInfo`, CE-agnostic `ALLOW`/`BLOCK` wire semantics, denial details, and v1 deferred items |

**Language placement update — 2026-09-10:** the narrative below records the former Rust decision
from 0027/0028. [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md) supersedes
that placement: the shared core and named adapters use Go, while Rust is limited to Envoy-hosted
Proxy-Wasm extensions.

## Superseded

**0002** is superseded by **[0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)**
(2026-07-29). 0002's *mechanism* claim survives — eBPF and Envoy filters are still the black-box
trace-propagation path — but its *destination* claim does not: traces are emitted into Cognition
Fabric ingestion over the `ioc.cf.tracing.v1` Tracing contract, not to OXP. Because the destination
sat in 0002's title and decision text, it was superseded rather than amended again. Its file is left
unedited apart from a status pointer, and its filename is unchanged so existing references resolve.

**0003**, **0005**, and **0008** were amended on 2026-07-29 to point at CF ingestion instead of OXP.
Each carries a pointer to 0009 in its `Status` line; the claims they exist to make are unchanged.

**0003** was amended again on 2026-07-30 by **[0010](0010-slim-mediation-endpoint-flavor.md)**: the
`traceparent` obligations are unchanged, but the carrier is transport-specific — HTTP headers on the
HTTP paths, SLIM message metadata on SLIM — and L9 traffic carries the episode URN alongside the
trace ID.

**0009's consequences** were amended on 2026-07-30 against the new architecture deck
(`specs/architecture.pptx`): the proxy has **no fabric read path**. CF attaches trajectory context to
the submitted item server-side, and the Cognition Engines — not the proxy — read the Cognition Store.
0009's decision is unchanged; two of its open consequences are now settled, closing Beads
`-m5z` and `-ezb`.

**0014** and **0015** (2026-08-13) both act on **0004**, and both leave its file unedited apart from
status pointers and two inline markers, per the 0002 precedent.
[**0014**](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) supersedes only
*naming*: the Enforcement contract is `ioc.cf.enforcement.v1` on service `Enforcement`, its submit RPC
is `GetDisposition`, and `/disposition` — which 0011 had demoted to "spec vocabulary" — is that RPC's
name. `ioc.ce.v1` and `Evaluate` survive in 0004, 0005, 0007, 0010, 0011 and 0013 as the historical
record; 0009's contract table was amended in place instead, because it is cited elsewhere as canonical.
[**0015**](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) supersedes 0004's *"chain
orchestration … stay proxy-side"* and its CE fail-mode consequence: CF dials the Cognition Engines, so
the proxy holds no CE connection, registry or chain. 0015 was **decided pending CF confirmation**, and
**CF confirmed it on 2026-08-24**: the Cognition Fabric Node owns CE orchestration, including sequencing
when a workflow calls for it. The superseding branch is closed — the retirements stand, and the
proxy-side chain does not come back. Beads `-4mm` closed; two things CF did not settle stay open on
their own beads (the deciding CE's identity on `-2my.1`, `GetInfo`'s aggregate semantics on `-4t7`).

**0001** gained status pointers on 2026-08-13. It is the ADR most people read first, and three later
decisions act on it: [0012](0012-the-proxy-only-applies-it-never-decides-locally.md) settled the local
fast-path question 0001 had explicitly left open, [0013](0013-allow-block-first-modify-and-inject-deferred.md)
re-targeted its four-disposition delivery scope (0013's own status already said it "re-targets scope set
in 0001" — the back-pointer was missing), and
[0014](0014-the-enforcement-contract-is-named-for-cf-not-the-cognition-engine.md) renamed the contract.
The four-disposition set in 0001 remains the **target**; only the delivery order changed.

**0015's latency consequence was carried through on 2026-08-14.** 0015's *Consequences* named only
[`../specs/slim-mediation.md`](../specs/slim-mediation.md) as budgeting the live path wrongly, but the
same single-CE framing sat in four other live places: the charter's latency design constraint and its
added-latency KPI, [`../specs/enforcement-rules.md`](../specs/enforcement-rules.md) step 3, and
[`../specs/enforcement-contract.md`](../specs/enforcement-contract.md). All now say **CF round-trip
aggregate**. The distinction is load-bearing rather than cosmetic: if CF fans out to the CEs
sequentially, *max over CEs* and *CF's aggregate* are different numbers, and the aggregate is the one
that lands on a live agent conversation. **0001** and **0012** keep the old wording in their bodies as
historical record, with status pointers here and in each file; beads `-2my.6`, `-bpj` and `-j5d` were
re-framed to ask CF for an end-to-end figure with CASA's verdict latency as an input to it.

**0016** (2026-08-14) re-targets **delivery scope**, and acts on no ADR's substance. The 2026-07-30
sequencing it supersedes never lived in an ADR at all — it sat in the charter, `roadmap.md` and
`architecture.md` — which is why 0016 exists: three documents agreeing with each other is not a
tracked decision, and the one that changed them was not recorded anywhere. **0007** and **0010** gain
status pointers and nothing else. 0007's six-flavor enumeration is unchanged; only which three of the
six December carries. 0010's argument for terminating SLIM sessions is unchanged; only its date, and
the narrowing of the December bar to point-to-point/SLIMRPC with group channels deferred. The
`-02j` epic moves from 2027-01-29 into December with its point-to-point children; its group-channel
child `-02j.2` stays on 2027-01-29, `-edg` (Cilium) keeps January, and `-ifh` stays unscheduled.

**0017–0020** (2026-08-28) were taken in one session and share a pattern worth naming: each closes a
question an earlier ADR had *explicitly* left open, and each resolves it toward a **visible
limitation over an invisible gap**. [0017](0017-the-container-supervisor-mediates-transparently-only.md)
answers the interception-mode question 0007 declined — transparent only, so the supervisor is
*unavailable* where the host refuses the capability rather than silently bypassable.
[0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) answers how SLIM and HTTP
coverage compose — they do not, so the LLM leg is documented as uncovered rather than assumed
mediated. [0020](0020-fail-closed-is-the-default-posture.md) supplies the value 0012 left open —
fail-closed, so a broken CF connection stops traffic rather than quietly disabling enforcement.
**0007**, **0010**, **0012** and **0016** gain status pointers and inline markers only; their bodies
are unedited, per the 0002/0004 precedent.

**0018 is the exception in that group, and the one to read carefully.** It does not close an open
question so much as reverse a two-week-old decision:
[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) had named the eBPF black-box
trace path a December deliverable, and doing so implicitly answered `-15c.2` — whether the proxy
ships a privileged eBPF loader — in the affirmative, as a side effect of dating a deliverable rather
than as an argued decision. Taken on its own terms, that question resolves the other way: the proxy
ships **no loader** and consumes only eBPF signal produced by tooling it does not own. Propagation
has no passive form, so the December deliverable goes with it. 0016's three-flavor claim survives
intact; the second half of its title does not. Its eBPF row is struck through in place rather than
deleted, and `-15c.1` loses its date rather than its existence.

**0021–0023** (2026-08-31) were taken in one session from
`../../../specs/enforcement-proxy-plan.html`, and unlike 0017–0020 none of them closes a question an
earlier ADR left open — they name things the record had been carrying **unnamed**.
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) names the per-deployment
component that all six flavors have always had: the repo map called the Envoy one a "filter adapter"
and the other five nothing at all. It renames the SLIM one to the **AgentBridge**, adopting the
vocabulary of IoC-BHAG ADR 0002 — which is itself marked *Proposed*, so this is the first ADR here
whose naming rests on an unratified decision elsewhere.
[0022](0022-an-optional-containment-layer-beside-the-agentbridge.md) adds the containment layer as an
**option, not a flavor**, so every "six flavors" and "six times" count in the set stays correct; its
whole load is carried by one distinction — it *contains* the egress leg
[0019](0019-agent-to-llm-http-is-outside-the-slim-coverage-boundary.md) declared uncovered, and does
not *mediate* it, so 0019's coverage table is unchanged and nothing new is claimed as enforced.
[0023](0023-the-agentbridge-is-the-default-flavor.md) is the one with a cost: it re-orders December so
the AgentBridge leads, which concentrates the project's only external dependency (`P9`, AGNTCY,
`-8gt`) onto the lead deliverable rather than the third of three. **0005**, **0007**, **0010**,
**0016** and **0019** gain status pointers and inline markers only; their bodies are unedited, per the
0002/0004 precedent, and **0010 keeps its filename and title** even though the name in both is now
retired.

**0024** (2026-08-31) is the third reduction in one direction and the largest.
[0013](0013-allow-block-first-modify-and-inject-deferred.md) removed `modify` and `inject` from the
initial delivery; [0018](0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) removed the eBPF
trace path from December; 0024 removes **tracing entirely, the contract spec included**, leaving
December with one CF contract instead of two. Read alongside
[0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md), which *added* a flavor, and
[0023](0023-the-agentbridge-is-the-default-flavor.md), which re-ordered the set onto its riskiest
member, the shape of the December commitment has changed in kind: **narrow and deep rather than
broad.** Its sharpest consequence is one no single document owned before — with no tracing, the
white-box/black-box distinction in [0008](0008-white-box-and-black-box-operating-models.md) has
nothing to show, because the two models differ only in who produces the trace. Black-box *mediation*
remains December's adoption argument; black-box *tracing* leaves with the rest.
**0003**, **0008**, **0009**, **0016** and **0018** gain status pointers only; nothing is retired, and
`ioc.cf.tracing.v1` stays architecture of record with no date.

**0025–0026** (2026-09-02) are the first pair in this set taken from **verification against an
external codebase** rather than from an internal argument, and that is what makes them unusual here.
[0025](0025-the-agentbridge-mediates-with-slim-alone.md) asked whether
[0010](0010-slim-mediation-endpoint-flavor.md)'s premise actually holds in SLIM's shipped source — it
does, so [0022](0022-an-optional-containment-layer-beside-the-agentbridge.md)'s containment layer
stays optional and nothing about the flavor changes. The value is in the by-catch. One of 0010's
quotations no longer resolves to any AGNTCY source, and the current implementation **contradicts** the
reading it was cited for; the *"Strong"* non-bypassability rating turns out to rest on a subscription
ACL that could not be found shipped (`-t5u`); and AGNTCY's own Channel Manager is plaintext-capable by
default, which removes the sharpest objection in front of `-02j.4`. Together these are the first
evidence that an architecture of record built on a moving external document needs re-verification, not
just citation — which is why 0025's largest consequence is a request for a **notice channel** on
`-8gt` rather than any change to the design.
[0026](0026-the-agentbridge-has-two-mediation-modes.md) then records the shape that verification
turned up: mediating **inside** AGNTCY's `agentbridge`, above MLS, where the plaintext already is.
Deliberately a **mode and not a seventh flavor**, following the same instinct 0021 and 0022 showed —
the counts are load-bearing because they are stable. Its honest cost is stated next to
[0023](0023-the-agentbridge-is-the-default-flavor.md)'s defaulthood claim: the hosted mode is
cooperative, so *the relay is the mode that claim refers to*. **0010**, **0021** and **0022** gain
status pointers only; their bodies are unedited apart from 0010's dated in-place correction, per the
0007 precedent.

**[0027](0027-the-agentbridge-runs-natively-in-rust.md), [0028](0028-rust-is-the-data-plane-language.md)
and [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md) close the last of the three
December gates [0016](0016-december-carries-three-flavors-and-the-ebpf-trace-path.md) opened, and they
have to be read as one decision in three parts.** 0027 answers the question
[0010](0010-slim-mediation-endpoint-flavor.md) declined —
**the AgentBridge is native Rust** — on two inputs 0010 did not have:
[0025](0025-the-agentbridge-mediates-with-slim-alone.md)'s verification that every SLIM primitive the
relay needs already ships, and a direct check of the Go binding surface, which exists and is
complete enough that the choice became a **cost comparison** rather than a capability question. What
tipped it is that 0010's argument against Rust — that it *"forks the mediation core"* — assumed a Go
supervisor **no ADR ever decided**. So 0028 draws the boundary 0027 alone would have left dangling:
**the data path is Rust, the control plane and the BFF are Go**, which settles the supervisor's
language and gives 0021's three adapters one host instead of three. 0029 is the precondition that
makes that split cheap rather than duplicative — the journal becomes an **RPC** to the Go controller,
so no adapter in any language owns a schema. The pattern is the one 0021 and 0022 established:
**place a component, change no count.** Six flavors, five adapter slots, three adapters, two outbound
contracts — all unchanged. Two costs are on the record rather than buried: PR #300's ~2,200 reviewed
Go lines are **superseded deliberately**, and the **Envoy filter adapter has no established Rust
host**, which lands on the primary production substrate and is why `-8pu` stays open. **0007**,
**0010** and **0021** take dated in-place corrections where their bodies asserted the runtime was
open; **0016**, **0022**, **0023** and **0026** gain status pointers only.

## Amended in place

**0007** was rewritten in place twice on 2026-07-30 — once to add the container-supervisor flavor and
once to add the SLIM mediation endpoint — taking it from four flavors to six. The number is stable
and the decision it records ("one `Disposition` contract, many mechanisms") is unchanged; only the
enumeration grew. The reasoning for the SLIM flavor is its own ADR,
**[0010](0010-slim-mediation-endpoint-flavor.md)**, because it rests on protocol properties that 0007
has no business explaining.

**0001** and **0002** were rewritten in place on 2026-07-29 rather than superseded by new files.
Their earlier form asserted that the L7 Envoy filter was "the sole allow/block decision point" and
that "eBPF and Wasm are correlation-only" — both contradicted by the current architecture, in which
the proxy also amends and injects, and eBPF/Envoy filters carry black-box trace propagation into the
fabric. The numbers are stable so existing references still resolve; the filenames changed to match
the new titles.
