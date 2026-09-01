# Team Assignment

<!-- kind: stable · source of truth: Confluence (org records); mirrored here for GitHub/TOME ingest -->

**T3:** Enforcement Proxy · **Area:** Cognition Fabric for Scaling · **BHAG:** Internet of
Cognition (IoC). This T3 owns the **Enforcement** node of the Cognition Fabric — the in-path
component that makes the fabric's Enforcing tier possible. See [`charter.md`](charter.md).

Assignment to this T3 is a venture role, not a reporting line. People keep their functional homes
for people leadership, coaching, and development.

## Roster

| Name | Function | Assignment | Responsibilities |
| --- | --- | --- | --- |
| Jean Diaconu | Engineering | Lead | **All global architecture decisions** and what becomes a tracked ADR in [`decisions/`](decisions/README.md); the [charter](charter.md); alignment with the **CF** T3. **Two of the three December flavors, including the lead one:** the **AgentBridge** — **the default flavor** since [decision 0023](decisions/0023-the-agentbridge-is-the-default-flavor.md) and December's lead deliverable — including terminating MLS at the enforcement domain, the optional **containment layer** ([decision 0022](decisions/0022-an-optional-containment-layer-beside-the-agentbridge.md)), and the **AGNTCY** relationship (`P9`, `P10`, our only counterparty outside the IoC portfolio — now gating the lead deliverable rather than the third of three). Plus the **sidecar + Envoy filter**, serving Kubernetes as the primary production substrate, and the shared core (`qmp`). Also the **eBPF black-box trace path** (`15c.1`) and its integration into the injected flavor (`9xf.1`). Both CF contracts as **architecture reviewer**, co-owned with Rafael. |
| Corentin Passeron | Engineering | Member | **The container supervisor flavor** — December flavor 2 of 3, the no-Kubernetes production path — plus the **Cilium flavor** (January follow-on), **the Kubernetes control plane and operator** (`9xf`: discovery, sidecar injection, the aggregator API), and **deployment tooling and packaging across every flavor**. **All L9 work and the L9 relationship**: L9 semantic enforcement, what L9 semantics we enforce, schema-churn containment, and alignment with the **L9** T3. |
| Rafael Silva (Rafa) | Engineering | Member | **All API contracts** — the Enforcement (`ioc.cf.enforcement.v1`) and Tracing (`ioc.cf.tracing.v1`) specs, co-owned with Jean. **The UIs** — the explorer UI, the proxy admin and configuration surface, and the observability console. Audit record and evidence surface; the white-box OpenTelemetry integration; the interceptor SDK path (unscheduled). |

Ownership above is directional for a three-person team — every member works across the stack, and
`bd` is authoritative for who holds a given issue (`bd list --json` carries `owner`). The flavor
assignments follow the December set in
[decision 0016](decisions/0016-december-carries-three-flavors-and-the-ebpf-trace-path.md); rebalanced
2026-08-14, again later the same day when the sidecar + Envoy flavor and the eBPF trace path moved
from Corentin to Jean — the `qmp` and `9xf` epics with their children — and a third time when
**`9xf` (control plane / operator) moved back to Corentin**, joining the deployment work it sits next
to. Corentin's flavor ownership is the container supervisor and Cilium; his Kubernetes ownership is
the operator, not the data path.

`9xf` is the T3's **second co-owned surface**, and it is split at the child level rather than shared
across one bead: Corentin holds **`9xf.2`** — operator discovery, sidecar injection, the aggregator
API — and Jean holds **`9xf.1`**, the black-box trace emit into CF ingestion that carries ADR 0016's
December eBPF deliverable alongside the propagator itself (`15c.1`). The split exists so that moving
the operator did not silently move the eBPF path back. **Neither half proves the black-box operating
model alone** — "enforcement from a deployment change alone" is `9xf.2`, "and the interaction reaches
CF correlated" is `9xf.1`, and M8 (`58t.7`) depends on both.

## Leadership & Decision Responsibility

- **Jean Diaconu — Engineering lead — decides on** all global architecture, scope boundaries, and
  what becomes a tracked ADR. **The SLIM flavor's architecture is his directly**, not delegated: the
  terminating-endpoint design, the MLS confidentiality trade (`-02j.4`), and which runtime hosts the
  mediator (`-02j.3`). He also carries **AGNTCY** — an external counterparty, so the relationship is
  the deliverable, not the code (`P9` in [`dependencies.md`](dependencies.md)).
- **Rafael Silva — decides on the contract surfaces and the UIs:** the shape of
  `ioc.cf.enforcement.v1` and `ioc.cf.tracing.v1`, and what the explorer, admin/config and
  observability surfaces expose. **Shared boundary:** the contracts are co-owned — Rafael holds the
  specification, Jean holds the architecture behind it and the CF-facing negotiation, and neither
  half is settled alone. Where a contract field encodes a flavor's semantics — SLIM addressing and
  the transport discriminator (`-02j.5`) is the live example — Rafael owns the field and Jean owns
  what it must mean.
- **Corentin Passeron — decides on L9-facing matters:** which L9 semantics the proxy enforces, and
  how we insulate ourselves from L9 schema churn (`ioc-scaling-enforcement-proxy-ses`). He is the
  T3's counterpart to the **L9 main protocol & CEs** T3; L9 questions do not route through the lead.
  **He also decides how a MAS is brought under mediation on Kubernetes** — discovery, what the
  operator injects, and the aggregator API (`-9xf`, `-9xf.2`) — which is the deployment-facing half
  of the Kubernetes flavor.
  **Shared boundaries, two of them:** where the L9 schema meets the submit contract, `-ses` and
  `-2my.1` are the same decision seen from two sides — Corentin owns the L9 half, Jean the contract
  half, and neither should be settled alone. And in the control plane, Corentin owns *what gets
  injected and how*, while Jean owns *what rides inside the injected pod* — the Envoy filter
  (`-qmp.1`), the eBPF propagator (`-15c.1`), and the trace emit that proves the black-box model
  (`-9xf.1`). An injection change that alters the trace path is not Corentin's alone.
- This T3 is **single-function (Engineering)**. It has no embedded Product, Ops, Marketing, Biz
  Dev, or Design member; those functions are engaged through the Area's Context Leader pod, where
  the Product–Engineering pair holds decision responsibility at the Area layer.
- Decisions that cross the Area boundary — the Enforcement contract, the Tracing contract, which CF
  surface exposes the Cognition Store, guardrail CE prioritization — are **shared with the CF T3**
  and are not this T3's to make alone. Open ones are in [`discussions.md`](discussions.md).
- Charter items awaiting Area-lead confirmation (the KPI target values) are tracked as
  `ioc-scaling-enforcement-proxy-j5d`.

## Advisors

None assigned. Advisors are not accountable members and are not counted in the team's core size —
if one is added, record the name and the area they advise on here.

## External / Partner Engagement Owners

| Partner / External Entity | Owner | Nature of Engagement |
| --- | --- | --- |
| — | — | None — no external engagements yet. |

Design-partner engagement is the T3's largest evidence gap: which end-to-end demos and which
partner use cases prove the charter's KPIs is an open discussion
(`ioc-scaling-enforcement-proxy-are`). Design Partner Engineering and Enterprise Reference
Implementations are separate portfolio teams; when an engagement lands, name its owner here.

## Peer T3s in the Area

Not team members, but the teams whose contracts this T3 depends on — see
[`dependencies.md`](dependencies.md).

| T3 | What they own | Our dependency |
| --- | --- | --- |
| **CF** | The Cognition Fabric itself — Cognition Store, COGS CE, trace ingestion, trajectory reconstruction, interaction plane | **Our only contract counterparty:** the Enforcement contract (`ioc.cf.enforcement.v1`), the Tracing contract (`ioc.cf.tracing.v1`), and Cognition Store findings |
| **OXP** | Cognitive observability, integration & enrichment | **None — no direct interface.** Trace ingestion moved to CF on 2026-07-29 ([ADR 0009](decisions/0009-traces-are-ingested-through-the-cf-tracing-contract.md)); OXP is an area peer, not a dependency |
| **L9 main protocol & CEs** | L9 message and interaction semantics | We mediate L9 interactions without owning their schema. **Owned on our side by Corentin** — the whole relationship, not just the code |
| **CASA CE**, **Security Detections CE**, **Detective Active Investigations CE** | Guardrail Cognition Engines | They are the consumers of the Enforcing tier we serve |
