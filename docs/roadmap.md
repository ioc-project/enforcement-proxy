# Roadmap

<!-- kind: dynamic · source of truth: GitHub — this file + .beads/issues.jsonl -->

## Intent

This roadmap covers **Aug 2026 → Dec 2026** (Q1–Q2 FY27) and lands one headline outcome: a
**working prototype and demo of end-to-end enforcement on a Kubernetes MAS on 2026-12-04**, in
which a Cognition Engine blocks, modifies, and injects into a live L9 interaction through the
Enforcing Cognition Fabric APIs. Everything below sequences toward that, because it is the proof of
the charter's central claim — that the fabric's Enforcing tier cannot exist without this proxy.

The roadmap is **backed by Beads (`bd`)**. The local Dolt database is the source of truth;
`.beads/issues.jsonl` is a passive export and the only Beads artifact a GitHub-only consumer can
read. Treat `bd` as authoritative for status; this file is the narrative and the dated commitment.

Time axis: the fiscal year runs **Aug 1 – Jul 31** (Q1 Aug–Oct, Q2 Nov–Jan, Q3 Feb–Apr, Q4 May–Jul;
FY numbered by the ending calendar year). **Early Dec 2026 is Q2 FY27.**

## Milestones

| Milestone | Target (Qtr / Month) | Outcome & Success Signal | MM/MS | Owner | Status |
| --- | --- | --- | --- | --- | --- |
| **M1** — Mediation foundation | Q1 FY27 / Sep'26 | Go module plus an Envoy HTTP filter that mediates an in-scope request and applies a stubbed `Disposition`. Establishes the shared mediation abstraction the other three flavors build on. **Signal:** the filter builds and returns a local `403` on a stubbed block. | MM | Corentin | Not started |
| **M2** — Enforcing CF API contract specified | Q1 FY27 / Sep'26 | The submit and `Disposition` message shapes are agreed and committed, covering `allow` / `block` / `modify` / `inject`, plus the fail-open-vs-fail-closed default. **Signal:** proto and spec committed, reviewed by the CF and CE teams. **The roadmap's highest-leverage milestone** — this contract is implemented four times over. | MM | Jean | Not started |
| **M3** — Black-box mediation on Kubernetes | Q1 FY27 / Oct'26 | An uninstrumented MAS is brought under mediation by a deployment change alone, with traces reaching OXP correlated end-to-end. **Signal:** no application code changed, and OXP reconstructs a trajectory. | MM | Corentin | Not started |
| **M4** — Block, modify and inject take effect | Q2 FY27 / Nov'26 | A real `Disposition` is applied to a live L9 interaction, including amendment and injection, and every amendment is reconstructable from the audit record. **Signal:** all three outcomes demonstrated, and the record carries both submitted and applied forms. | MM | Jean | Not started |
| **M5** — White-box OTel trace path | Q2 FY27 / Nov'26 | An instrumented MAS emits to OXP through an OpenTelemetry-based SDK, reported separately from the black-box path. **Signal:** 100% trace completeness white-box, ≥95% black-box, as distinct figures. | MM | Rafa | Not started |
| **M6** — Time to first enforcement under 30 min | Q2 FY27 / Nov'26 | The interceptor SDK delivers a mediated interaction with an applied `Disposition` from a clean checkout, with no cluster. **Signal:** the under-30-minute KPI measured. | MM | Rafa | Not started |
| **M7** — Cilium flavor scoped | Q2 FY27 / Nov'26 | Answered with evidence: can Cilium mediate L7 L9 messages, or only propagate traces? **Signal:** the mediate-vs-observe question closed and the epic's scope set. | MM | Corentin | Not started |
| **M8** — **Working prototype + demo** | **Q2 FY27 / 2026-12-04** | End-to-end enforcement on a Kubernetes MAS: sidecar + Envoy flavor, black-box traces into OXP, ≥1 out-of-process CE guardrail exercising block/modify/inject, and a dashboard showing what was allowed, changed, and blocked with reasons. **Signal:** the demo runs, and every charter KPI has a measured value. | MM | Jean | Not started |

All milestones are **Market Making**, matching the charter's Alignment section — this is
foundational fabric infrastructure whose value is unlocked by the governance engines above it.

## Delivery Plan

| Deliverable | Workstream | Target Date | Release Type | Supports Milestone | Owner | Status |
| --- | --- | --- | --- | --- | --- | --- |
| Backend Go module + Envoy filter skeleton reaching the mediation point (`qmp.1`) | Enforcement core | 2026-09-04 | Prototype | M1 | Corentin | Not started |
| Shared mediation abstraction for all four flavors (`qmp`) | Enforcement core | 2026-09-04 | Prototype | M1, M7 | Corentin | Not started |
| Enforcing CF API contract — proto + spec (`2my.1`) | Fabric APIs | 2026-09-11 | **Spec** | M2 | Jean | Not started |
| `traceparent` preserve / create / forward / log across mediated paths (`15c`) | Observability | 2026-10-16 | Prototype | M3 | Rafa | Not started |
| Operator: MAS port discovery + sidecar & EnvoyFilter injection (`9xf.1`) | Control plane | 2026-10-16 | Prototype | M3 | Corentin | Not started |
| Audit record with submitted and applied forms (`06w`) | Evidence | 2026-10-30 | Prototype | M4, M8 | Rafa | Not started |
| Apply `block`, `modify`, `inject` on a live L9 interaction (`qmp.2`) | Enforcement core | 2026-11-13 | Prototype | M4 | Jean | Not started |
| OXP trace emit + trajectory consumption, black-box (`3dz`) | Observability | 2026-11-20 | Prototype | M3, M8 | Rafa | Not started |
| White-box OpenTelemetry SDK trace path (`3dz.1`) | Observability | 2026-11-20 | Prototype | M5 | Rafa | Not started |
| Interceptor SDK (Python): interception, in-process `traceparent`, inline disposition (`ifh.1`, `j3c.1`–`j3c.4`) | SDK data path | 2026-11-20 | Prototype | M6, M8 | Rafa | Not started |
| Cilium flavor spike — mediate or observe only? (`edg.1`) | Data paths | 2026-11-27 | Prototype | M7 | Corentin | Not started |
| Cognition Store `Publish` / `Retrieve-Notify` consumption (`hck`) | Fabric integration | 2026-12-04 | Prototype | M8 | Jean | Not started |
| L9-derived disposition on a whole interaction (`fm0`) | Fabric APIs | 2026-12-04 | Prototype | M8 | Jean | Not started |
| Explorer UI showing submitted vs applied form (`3sm`) | UI | 2026-12-04 | Prototype | M8 | Rafa | Not started |
| Helm charts + manifests for the sidecar and Cilium flavors (`vpf`) | Deployments | 2026-12-04 | Prototype | M8 | Corentin | Not started |
| **End-to-end prototype + live demo** (`58t.7`, `58t.1`–`58t.5`) | Demo | **2026-12-04** | **Prototype + Demo** | M8 | Jean | Not started |
| SDK vs cluster-flavor comparison and when-to-use matrix (`j3c.5`) | SDK data path | 2026-12-04 | Demo | M8 | Rafa | Not started |
| TypeScript/JS SDK parity (`j3c.6`) — stretch | SDK data path | — | Prototype | — | Rafa | Not started |
| PRFAQ / one-pager (`58t.6`) — optional | Pitch | — | Paper | M8 | Jean | Not started |

Nothing is scheduled as **OSS** or **CSS** in this window. December is a working prototype and demo,
not a release.

## Epics

The epics **are** the roadmap. IDs carry the `ioc-scaling-enforcement-proxy-` prefix.

| Pri | Epic | Role in IoC | Beads ID | Due |
|-----|------|-------------|----------|-----|
| P1 | **Enforcement proxy core** | Mediate L9 conversations + tool calling; apply the `Disposition`. The substrate everything rides on. | `qmp` | 2026-11-13 |
| P1 | **Cognition Engine integration** | Serve the **Enforcing Cognition Fabric APIs** and honor the returned `Disposition`. The contract four data paths implement. | `2my` | 2026-09-11 |
| P1 | **Trace correlation — `traceparent` propagation** | Correlation across mediated paths, split white-box / black-box; the input OXP needs for trajectories. | `15c` | 2026-10-16 |
| P1 | **OXP integration — cognitive observability & enrichment** | Emit traces for trajectory reconstruction; **consume** OXP trajectories to enrich submissions. | `3dz` | 2026-11-20 |
| P1 | **Request logging & audit** | The evidence: submitted form, disposition, applied form. Makes amendment falsifiable. | `06w` | 2026-10-30 |
| P1 | **L9 semantic enforcement** | Dispositions about a whole L9 interaction, not a lone message. | `fm0` | 2026-12-04 |
| P1 | **Cognition Fabric integration (Enforcement node)** | **Consume signals** from the Cognition Store and CF; the proxy primarily enforces. | `hck` | 2026-12-04 |
| P1 | **Control plane / operator** | Kubernetes-first: discovery, sidecar injection, aggregator API. | `9xf` | 2026-10-16 |
| P1 | **Cilium flavor** *(new)* | Enforcement as a property of the cluster's eBPF data plane. | `edg` | 2026-11-27 |
| P1 | **Interceptor SDK data path** *(new)* | Dev/test flavor and the project's **adoption accelerator**. Supersedes `j3c` and `fse`. | `ifh` | 2026-11-20 |
| P1 | Docs & charter realignment to the GATS architecture | Realign every document to the current architecture. | `4cp` | 2026-07-31 |
| P2 | **Explorer UI (frontend)** | Browse records, follow traces, see what a disposition changed. | `3sm` | 2026-12-04 |
| P2 | **Deployments** | Helm/Docker/minikube for every flavor, including Cilium and SDK packaging. | `vpf` | 2026-12-04 |
| P2 | **Hackathon: Cognition Firewall** | The demo vehicle; carries the December end-to-end milestone. | `58t` | 2026-12-04 |

**Retired:** hackathon epic `j3c` (Cognition SDK) and discussion `fse` were **superseded** by the
Interceptor SDK data path epic `ifh` — the SDK graduated from exploration to a first-class P1
roadmap item. `j3c`'s six child tasks were reparented under `ifh`.

## Progress Summary

**Status: pre-implementation, and this reporting period was documentation work.** No source code
exists yet; every deliverable above is *Not started*.

What changed: the whole documentation set was realigned to the current architecture. The proxy is
now correctly described as mediating all L9 conversations and tool calling and applying a
`Disposition` — including **modify** and **inject** — obtained through the Enforcing Cognition
Fabric APIs, replacing the earlier and narrower "Envoy is the sole allow/block point" framing. ADRs
0001 and 0002 were rewritten in place; 0007 (four deployment flavors) and 0008 (white-box /
black-box) were added. The Cilium flavor and the interceptor SDK became dedicated P1 epics, and
eight new `docs/` templates landed.

Health is **amber**, for three reasons. The **Enforcing CF API contract is unspecified** and is
implemented four times over, so it is the single highest-leverage open item and M2 is the milestone
to protect. There is **no agreed reference MAS**, while every charter KPI is measured "in the
reference MAS". And four **charter KPI targets remain unconfirmed**, notably the added-latency
budget that bounds the design. No dates have slipped, because none were previously committed — this
roadmap sets the first dated commitments.

See [`status.md`](status.md) for the weekly view and [`issues.md`](issues.md) for the risk log.

## Dependencies & Open Questions

**Dependencies** — full detail and the graph in [`dependencies.md`](dependencies.md).

- **CASA and the Detective Investigations enforcement layer depend on this T3** — neither can act on
  a MAS until the proxy is in-path. We are on their critical path, which is the strongest argument
  for protecting the December date.
- **This T3 depends on OXP** for trace ingest and trajectory reconstruction (target Oct 2026,
  interface not yet agreed — gates the enrichment half of M3 and M5).
- **This T3 depends on CF** for the Cognition Store contract (target Nov 2026, and it is unresolved
  whether the contract is CF's or OXP's — gates M8's fabric-integration deliverable).
- **This T3 depends on L9** for message and interaction semantics; the schema is still evolving, so
  the submit contract must be versioned independently of it.
- **Everything depends on M2.** The `Disposition` contract is the roadmap's one true bottleneck.

**Open questions** — full detail in [`discussions.md`](discussions.md); list them with
`bd list --label=discussion`.

| Question | Why it matters here | Beads ID |
|---|---|---|
| Enforcing CF API contract shape | Gates M2 and therefore the whole plan | `2my` |
| Which CE is the first Enforcing-tier consumer — CASA or Detective Investigations? | Determines who is on the M8 critical path | `pon` |
| Is the Cognition Store part of OXP or of CF? | Determines who the M8 fabric dependency is with | `ezb` |
| Which cognitive challenges does the proxy detect itself? | Bounds M4's and `fm0`'s scope | `7zk` |
| Non-bypassability across vendor/org trust boundaries | Bounds what M3's black-box coverage can claim | `4fo` |
| Which end-to-end demos prove the KPIs? | **M8 has no venue until this is answered** | `are` |
| Mycelium playground vs MAS-Lab as the reference MAS | Same — M8 needs a target environment | `40p` |
| Can Cilium mediate, or only observe? | Determines whether `edg` is an enforcement or observability epic | `edg` |
| KPI targets and OXP/OXB naming | The charter cannot be presented as final | `j5d` |

## How to read the roadmap

With the CLI:

```bash
bd prime                     # load workflow context (run first / after compaction)
bd ready                     # issues ready to work — the live build order
bd list --status=open        # everything open, including the epics
bd show <id>                 # full detail for one epic or issue
bd list --label=discussion   # open questions
bd stats                     # open/closed/blocked counts
```

Without the CLI — for example the TOME ingest agent, which can only read files over GitHub — derive
the roadmap from `.beads/issues.jsonl`. See [`../.tome/wiki.md`](../.tome/wiki.md) for the exact
procedure.
