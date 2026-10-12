# Charter

<!-- kind: stable -->

Current commitments are stated here; historical changes remain in the ADRs. Work state and dates
for individual tasks live in Beads. Architecture and implementation evidence are in
[architecture.md](architecture.md).

## Problem Statement

Governance services need a point where a decision can stop an agent interaction before it takes
effect. Observing a violation after delivery cannot undo that delivery. This project supplies
that enforcement mechanism at configured MAS communication boundaries.

## Why Now

The portfolio needs a repeatable demonstration that CF/CE decisions can affect a live interaction.
A published CF contract and working HTTP/audit foundation make adapter integration startable.
The remaining content-input agreement must be resolved before claiming semantic authorization.

## Alignment

The project is the Enforcement node of Cognition Fabric for Scaling within the IoC BHAG. The proxy
applies decisions; CF supplies context and orchestrates CEs. OXP is a peer without a direct proxy
contract. [Dependencies](dependencies.md) owns cross-project relationships.

## Scope, Assumptions & Boundaries

**Accepted delivery:** working prototype and demo on **2026-12-15**, with AgentBridge relay as lead,
Kubernetes/Envoy as the second flavor, deployed through explicit manifests. Initial outcomes are allow/block.
AgentBridge's December target is point-to-point A2A/SLIMRPC and separately validated native
MCP/SLIM tools paths; group channels are deferred. The first integration demo is A2A only.

Full tracing and modify/inject are deferred. Trace identity stays in enforcement/audit; ADR 0030
requires traceparent propagation in the Envoy composition. These are not claims of CF trace export.
[ADR 0035](decisions/0035-proposed-delivery-sequencing.md) defers the supervisor and automatic
injection without replacement dates. Supervisor re-entry requires a named adopter, validated
implementation and an explicit scope/capacity decision; manifests precede operator automation.

In scope: adapter mediation, shared Go core, CF client, explicit failure posture, evidence and
packaging for supported traffic. Out of scope: authoring production CEs, fabric storage/context
lookup, TLS/CONNECT interception, general bypass prevention and unimplemented transports.
A deterministic external CE is a disclosed integration fixture under ADR 0034.

“All configured traffic” is bounded by the supported transport, direction, visible payload and
actual interception path. An unmatched route, opaque HTTPS or a different SLIM node is not
silently counted as covered. Agent-to-LLM HTTPS is outside the AgentBridge boundary. Containment
constrains reach but does not mediate or add to the coverage numerator.

CF submissions are currently reference-only. The exact-item/content path remains unresolved with
CF (proposed ADR 0033). The journal is best effort, not guaranteed complete durable evidence.
MLS termination gives the enforcement domain plaintext access. ADR 0039 accepts that trade on the
owner's review (no independent review), with guarantees that still need release verification.

## Ideal Customer Profile (ICP)

Platform/SRE owners of enterprise MAS on Kubernetes are the primary users; governance/security
teams consume enforcement evidence and operate CEs. Developers seeking cooperative in-process
adoption are a secondary audience served by the unscheduled SDK target. Under ADR 0040 the NOA
owners are the internal design partner, cited as a use case but not measured. No external partner
validation is claimed, and NOA, a modified white-box sample, does not show third-party compatibility.

## Goals

1. CF-selected CE decisions affect live configured interactions through an in-path proxy.
2. Initial supported adapters apply allow/block faithfully and fail explicitly on unsupported actions.
3. Demonstrate adoption requirements honestly: caller configuration, deployment changes or image
   changes are named, and arbitrary-MAS compatibility requires independent validation.
4. Produce useful evidence without attributing transport failures to a CE or claiming lossless audit.
5. Preserve one Go core and clear CF/mediation-core ownership as adapters are added.

## KPIs

| Metric | Definition and target | Scope / status |
|---|---|---|
| Mediation coverage | 100% of independently enumerated supported/configured test items enter mediation; report decision failures separately | Measured at MAS-Lab (ADR 0040): SRE scenario for AgentBridge A2A; MCP and Envoy HTTP item sets owed by M8; reported per flavor/protocol; excludes supervisor, groups/hosted mode, opaque HTTPS and unmatched routes |
| Disposition fidelity | 100% of supported returned allow/block dispositions applied correctly; zero upstream calls for denied items | Independently instrument upstream; audit alone is insufficient |
| Added latency | Measure p50/p95/p99 incremental end-to-end latency against the same unmediated path | Numeric target awaits Area/CF agreement (`-j5d`, `-2my.6`); 2s timeout is not the SLO |
| Evidence completeness in acceptance runs | Expected final records queryable, no duplicates, zero observed drops for the controlled run | Release validation, not a crash-durability guarantee |
| Time to first enforcement | Under 30 minutes from clean checkout via SDK | Existing target, unscheduled; no current SDK quickstart |
| Enforcing-tier consumers | At least one production CE, target CASA or Detective Investigations, exercising block | December target; deterministic fixture does not satisfy it |

Baselines must be measured on the named environment and revision; the old universal “0, no
implementation” baseline is obsolete. ADR 0040 fixes the venue (MAS-Lab), the partner tie and each
KPI's measurement inside the scenario. Numeric targets and Area sign-off remain open (`-j5d`).

### Retired targets

Trace completeness in CF and modify/inject fidelity left the dated prototype under ADRs 0024 and
0013. They remain future targets. The earlier eBPF propagation delivery was retired by ADR 0018.
The supervisor and automatic injection left December under ADR 0035; explicit Kubernetes
manifests now satisfy the deployment requirement. No historical commitment is silently deleted; the ADRs retain the rationale and dates.

## Blast Radius

The proxy can deny or delay every configured interaction. Fail-closed CF failure can reduce
availability; fail-open must be explicit and auditable. Audit capture can contain sensitive data,
so bounds/redaction and access control matter. Evidence loss and uncovered routes limit claims.
MLS termination changes the confidentiality boundary. ADR 0039 states the guarantees the enforcement
domain must hold, and each deployment still decides whether it accepts the trade.

## Optionality

Retain the working Go/Envoy implementation while adding the Go AgentBridge. SHADI containment is
optional for relay mode. Hosted mode, Cilium, SDK, group mediation and richer dispositions remain
separate investments. Scope changes require an accepted ADR and corresponding Beads/KPI update.

## Outcome / Exit Condition

The accepted December bar is complete only with the committed adapters/protocols, a real CF/CE
integration, explicit allow/block/failure behavior, independently verified upstream effects,
queryable expected evidence in controlled tests, measured latency and an honest coverage narrative.
An integration-profile OpenMic demo is a useful intermediate milestone, not the entire exit condition.
