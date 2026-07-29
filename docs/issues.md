# Issues & Risk Log

<!-- kind: dynamic · source of truth: GitHub (this file) + Beads -->

Issues, risks, and **disagreements**. One row per item, most consequential first. Anything that
turns into schedulable work gets a Beads issue; this file is the standing record of *why it
matters*, including the items that are risks rather than tasks.

Severity: **High** = threatens a charter goal or the December milestone · **Medium** = costs
rework or slips a milestone · **Low** = worth watching.

## Open

| # | Issue / risk | Type | Severity | Why it matters | Mitigation / next step | Owner | Tracked as |
|---|---|---|---|---|---|---|---|
| I1 | **The Enforcing CF API contract is unspecified.** No agreed shape for the submitted item or the returned `Disposition`. | Blocker | **High** | Four data paths (sidecar+Envoy, eBPF, Cilium, SDK) all implement this one contract, as do all CE integrations. Every week it stays open multiplies rework. | Specify it as a P1 deliverable ahead of implementation; circulate with the CF and CASA teams for review. | Jean | `-2my`, [`discussions.md`](discussions.md) #1 |
| I2 | **`modify` and `inject` correctness has no analogue in an allow/block design.** A faulty amendment silently puts content into an agent conversation that no participant said. | Risk | **High** | It is invisible: it corrupts the trajectory OXP reconstructs, and CE findings published to the Cognition Store may then be built on falsified input. Worse than a false block, which at least announces itself. | Make the audit record carry both the submitted and applied forms so any amendment is reconstructable; treat amendment as opt-in per CE until it is proven. | Jean | [`architecture.md`](architecture.md) risk 2 |
| I3 | **Latency on the live conversation path.** Mediation plus a CE round-trip is synchronous on the critical path. | Risk | **High** | An enforcement layer that visibly slows agents down gets switched off, and a disabled proxy provides zero enforcement. The budget is also an unconfirmed KPI. | Confirm the p95 budget with Area leads; design the fail-open/fail-closed default explicitly rather than by accident. | Jean | `-j5d`, `-2my` |
| I4 | **Non-bypassability in gray-box MAS.** A workload that routes around the proxy is unenforced, while the audit record shows only what did traverse. | Risk | **High** | Other teams are promising governance guarantees that rest on our coverage. "Enforced" must not silently mean "enforced for the traffic that happened to arrive". | Scope bypass prevention explicitly (currently out of scope in the charter) and state the guarantee's boundary in every deliverable. | Corentin | `-4fo` |
| I5 | **Cilium and Envoy-filter data paths risk duplicate mediation logic.** | Risk | Medium | Two eBPF-adjacent implementations of the same submit/apply logic doubles maintenance, and the abstraction is cheapest to draw before either exists. | Decide the shared mediation abstraction as part of the proxy core, not after the Cilium spike. | Corentin | [`discussions.md`](discussions.md) #8 |
| I6 | **Design-partner evidence gap.** No committed end-to-end demo or partner use case yet. | Issue | Medium | The charter's KPIs are all measured "in the reference MAS", and there is no agreed reference MAS. Without one, December's prototype has no venue. | Settle the validation environment (Mycelium vs MAS-Lab) and pick one demo scenario. | Jean | `-are`, `-40p` |
| I7 | **Cognition Store ownership is ambiguous.** The architecture says it is "potentially part of OXP". | Issue | Medium | Determines whether the fabric-context dependency is with CF or OXP, and therefore who we negotiate the contract with. | Resolve with the CF and OXP T3s. | Jean | `-ezb` |
| I8 | **Charter KPI targets unconfirmed.** Four target values, notably the latency budget, are marked `_(confirm)_`. | Issue | Medium | The charter cannot be presented as final, and "success" is undefined for those metrics. | Circulate the charter with Area leads. | Jean | `-j5d` |
| I9 | **OXP vs "OXB" naming.** The team has used both; the portfolio deck says OXP. | Issue | Low | Cosmetic, but it fragments search and confuses ingest across TOME. | Confirm with Area leads and normalize every document to one spelling. | Jean | `-j5d` |
| I10 | **L9 message schema is still evolving.** | Risk | Medium | Churn in the schema propagates directly into what the proxy submits to the Enforcing tier. | Version the submit contract independently of L9's schema so it can absorb changes. | Jean | [`dependencies.md`](dependencies.md) P1 |
| I11 | **Almost no CI.** The only workflow is the Beads → GitHub Issues sync. | Issue | Low | Nothing checks doc-link integrity, that `.beads/issues.jsonl` is current, or the heading contracts TOME depends on. Drift is caught by hand today. | Add a docs/beads consistency check once implementation begins. | Rafa | — |
| I13 | **The Beads → GitHub Issues sync is idempotent only if its state is pushed back.** The bead→issue mapping lives in `external_ref` (durable in Dolt), but `.beads/sync-state.json` is gitignored and does not travel. If the workflow's `bd dolt push` step is skipped or fails, the next run sees no mapping and opens **duplicate** GitHub issues. | Risk | Medium | A duplicate-issue storm in a shared org repo is noisy and tedious to unwind. | The workflow pushes `refs/dolt/data` after every live sync, serializes runs via a `concurrency` group that queues rather than cancels, and stays dry-run until `BEADS_GITHUB_SYNC_ENABLED=true`. Watch the first live run. | Rafa | `-5uh` |
| I12 | **Beads git hooks are not installed.** `.beads/hooks/` exists but `.git/hooks/` holds only samples. | Issue | Low | The JSONL export is effectively manual, so TOME can read a stale roadmap. | Install the hooks, or make the export step explicit in the session-close protocol. | Rafa | — |

## Disagreements

Recorded per the template's requirement that this log include disagreements — a disagreement is
open until it becomes an ADR or is explicitly dropped.

| # | Disagreement | Positions | State |
|---|---|---|---|
| D1 | **Is the interceptor SDK a data path or a product?** | *Data path:* it is dev/test tooling and an adoption ramp; production enforcement is the Kubernetes flavors, because the SDK requires workload cooperation and so cannot cover gray-box MAS. *Product:* an in-process guardrail library shipped with agent frameworks is the surface most developers will ever touch, and treating it as tooling under-invests in it. | **Partly settled.** [ADR 0007](decisions/0007-deployment-flavors.md) scopes it as a supported data path and adoption accelerator; the charter records the product reading under [Optionality](charter.md). Revisit if SDK adoption outpaces the cluster flavors. |
| D2 | **Should the proxy ever decide, or only apply?** | *Only apply:* the proxy is mechanism, CEs are policy — a local rule inside the proxy creates a second, harder-to-audit decision path. *Sometimes decide:* a local fast-path rule avoids a CE round-trip on obvious cases and bounds the latency risk in I3. | **Open.** Bears directly on I3. Resolve alongside the Enforcing CF API contract. |
| D3 | **Does Cilium mediate, or only observe?** | *Mediate:* a Cilium flavor that cannot apply a disposition is not an enforcement flavor at all. *Observe:* Cilium's strength is L3/L4 and flow visibility; L7 L9-message mediation belongs to Envoy, so Cilium should carry trace propagation only. | **Open.** [`discussions.md`](discussions.md) #8. Determines whether the Cilium epic is an enforcement or an observability deliverable. |

## Resolved

| # | Issue | Resolution |
|---|---|---|
| R1 | Docs described a pure allow/block proxy, contradicting the architecture's block/modify/inject | ADRs [0001](decisions/0001-mediation-and-disposition-at-the-mas-boundary.md) and [0002](decisions/0002-ebpf-and-envoy-filters-propagate-traces-to-oxp.md) rewritten; charter, architecture, specs, and epics realigned |
| R2 | `.tome/wiki.md` instructed the TOME ingest agent to run `bd prime` / `bd ready`, which it cannot do | Rewritten to derive the roadmap from `.beads/issues.jsonl` via GitHub file reads |
| R3 | Two Beads epics referenced a `docs/hackathon.md` that did not exist | [`hackathon.md`](hackathon.md) added |
| R4 | ADR 0005 claimed Cognition Fabric integration was a P2 epic; Beads had it P1 | ADR 0005 corrected |
| R5 | `docs/` was missing 8 of the 10 templates required by the org template spec | All 10 present — see [`README.md`](README.md) |

## How to work these

```bash
bd list --status=open        # scheduled work
bd show <id>                 # detail for a tracked item
```

Add a row here when an issue or risk is identified, even if it never becomes a task — risks and
disagreements are the point of this log. Move rows to **Resolved** rather than deleting them.
