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
Pre-decision evidence and call/session binding are owner-confirmed complete; versioned
production CE qualification remains open before claiming production semantic coverage.

## Alignment

The project is the Enforcement node of Cognition Fabric for Scaling within the IoC BHAG. The proxy
applies decisions; CF supplies context and orchestrates CEs. OXP is a peer without a direct proxy
contract. [Dependencies](dependencies.md) owns cross-project relationships.

## Scope, Assumptions & Boundaries

**Production audit boundary:** CFN stores the audit records; the production proxy includes no
UI or database. The local Explorer/internal database exist for proxy debugging. CFN audit-ingestion
contract/client and production packaging remain explicit implementation gaps on current main
(`hck.2`, `hck.3`, `vpf.2`), distinct from the implemented settings and internal debug writer.

**Accepted delivery:** working prototype and demo on **2026-12-15**, with SHADi AgentBridge sender authorization as lead (ADR 0041),
Kubernetes/Envoy as the second flavor, deployed through explicit manifests. Initial outcomes are allow/block.
AgentBridge uses trusted sender hosts over direct point-to-point SLIM. Native MCP tools use a
separate experimental sender extension and need their own dependency/release qualification;
group channels are deferred. The first integration demo is A2A only.

Full tracing and modify/inject are deferred. Trace identity stays in enforcement/audit; ADR 0030
requires traceparent propagation in the Envoy composition. These are not claims of CF trace export.
[ADR 0035](decisions/0035-proposed-delivery-sequencing.md) removes the supervisor and automatic
injection from December. Supervisor remains deferred; re-entry requires a named adopter, validated
implementation and an explicit scope/capacity decision. [ADR 0037](decisions/0037-istio-is-the-first-automatic-kubernetes-injection-substrate.md)
restores automatic injection as a separate planned workstream after explicit manifests and its
phase-zero qualification gate. Scoped operator implementation and bounded NOA Minikube
qualification landed on main with PR #347 on 2026-10-28; production outbound identity and
secure-journal/release qualification remain separate gates.

In scope: adapter mediation, shared Go core, CF client, explicit failure posture, evidence and
packaging for supported traffic. Out of scope: authoring production CEs, fabric storage/context
lookup, TLS/CONNECT interception, general bypass prevention and unimplemented transports.
A deterministic external CE is a disclosed integration fixture under ADR 0034.

“All configured traffic” is bounded by the supported transport, direction, visible payload and
actual interception path. An unmatched route, opaque HTTPS or a different SLIM node is not
silently counted as covered. Agent-to-LLM HTTPS is outside the AgentBridge boundary. Containment
constrains reach but does not mediate or add to the coverage numerator.

CF submissions are reference-only; the application trace/span pair is published and consumed
under ADR 0036. On 2026-10-28 Rafael confirmed pre-decision evidence and exact call/session
binding as proven (`2my.4`, `3aam` closed). Production release qualification remains separate;
proposed ADR 0033 does not block current adapter integration. The journal is best effort,
not guaranteed complete durable evidence.
ADR 0041 replaces the former MLS-terminating relay with trusted sender hosts. ADR 0039 records
the historical relay trade; current sender identity, credential custody and MLS guarantees still
need deployment qualification.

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
| Mediation coverage | 100% of independently enumerated supported/configured test items enter mediation; report decision failures separately | MAS-Lab is the validation venue (ADR 0040); NOA replaces the historical SRE scenario (`58t.1` closed). The lab run and MCP/Envoy HTTP item sets remain owed by M8; reported per flavor/protocol; excludes supervisor, groups/hosted mode, opaque HTTPS and unmatched routes |
| Disposition fidelity | 100% of supported returned allow/block dispositions applied correctly; zero upstream calls for denied items | Independently instrument upstream; audit alone is insufficient |
| Decision timing | Report CF `GetDisposition` wait separately from local processing and end-to-end duration | Rafael accepted the proxy-local latency concern as resolved on 2026-10-28 (`bpj`, `2my.6` closed); no new isolated measurement is claimed. Area KPI targets remain `j5d`; a timeout is not a percentile SLO |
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
so bounds/redaction and access control matter. The NOA demos additionally install a scoped
namespace eBPF MCP ingress guard; it provides packet isolation, not CF policy decisions or tracing. Evidence loss and uncovered routes limit claims.
Trusted sender hosts handle application plaintext and credentials; identity/MLS and isolation
guarantees require deployment evidence. Historical relay termination is recorded in ADR 0039.

## Optionality

Retain the shared Go core, Go/Envoy filter and Rust SHADi sender hosts. Optional containment
adds no mediation coverage. Hosted mode, Cilium, SDK, group mediation and richer dispositions remain
separate investments. Scope changes require an accepted ADR and corresponding Beads/KPI update.

## Outcome / Exit Condition

The accepted December bar is complete only with the committed adapters/protocols, a real CF/CE
integration, explicit allow/block/failure behavior, independently verified upstream effects,
queryable expected evidence in controlled tests, measured latency and an honest coverage narrative.
An integration-profile OpenMic demo is a useful intermediate milestone, not the entire exit condition.
