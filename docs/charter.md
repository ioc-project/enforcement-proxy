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

IoC Enforcement Proxy supplies the enforcement component of Cognition Fabric, within the
Cognition Fabric for Scaling portfolio area of the IoC BHAG. The proxy
applies decisions; CF supplies context and orchestrates CEs. OXP is a peer without a direct proxy
contract. [Dependencies](dependencies.md) owns cross-project relationships.

## Scope, Assumptions & Boundaries

**Audit boundary:** CFN stores audit records. Under [ADR 0047](decisions/0047-cfn-only-audit-without-proxy-persistence.md),
the OSS proxy has no UI, database, BFF, settings API or local history. Adapters deliver directly
through bounded volatile queues. Local debug persistence has been removed. OpenShell audit
variants use the published CFN extension and shared append client, with named local native
campaigns recorded in the [audit specification](specs/audit-persistence-settings.md#implementation-and-acceptance).
Release-profile audit qualification remains open (`hck.2`). Audit availability does not disable
enforcement. Production CFN/CE compatibility and transport/packaging qualification remain open
(`hck.1`, `vpf.2`).

**Accepted delivery:** working prototype and demo on **2026-12-15** under [ADR 0045](decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md):
Sidecar (Kubernetes/Envoy through explicit manifests), an OpenShell supervisor-middleware adapter that
replaces the proxy-owned supervisor, and AgentBridge A2A/MCP over HTTP/1.x running in OpenShell
sandboxes. Initial outcomes are allow/block. SHADi sender authorization over direct SLIM (ADR 0041) is
postponed to a later release: A2A is done, and MCP support is in progress with the SHADi maintainers
but needs more time than December allows. Its code stays on main without a release claim. The experimental native MCP sender and group channels follow SHADi.
The first integration demo was A2A only.

Full tracing and modify/inject are deferred. Trace identity stays in enforcement/audit; ADR 0030
requires traceparent propagation in the Envoy composition. These are not claims of CF trace export.
[ADR 0035](decisions/0035-proposed-delivery-sequencing.md) removed the proxy-owned supervisor and automatic
injection from December; ADR 0045 replaces that supervisor with OpenShell's supervisor middleware rather
than building one. [ADR 0037](decisions/0037-istio-is-the-first-automatic-kubernetes-injection-substrate.md)
restores automatic injection as a separate planned workstream after explicit manifests and its
phase-zero qualification gate. Scoped operator implementation and bounded NOA Minikube
qualification landed on main with PR #347 on 2026-10-28. Protected outbound identity and automatic
setup now have bounded local Kubernetes evidence; production CF/CE, CFN delivery and release
qualification remain separate gates.

In scope: adapter mediation, shared Go core, CF client, explicit failure posture, evidence and
packaging for supported traffic. Out of scope: authoring production CEs, fabric storage/context
lookup, TLS/CONNECT interception, general bypass prevention and unimplemented transports.
A deterministic external CE is a disclosed integration fixture under ADR 0034.

“All configured traffic” is bounded by the supported transport, direction, visible payload and
actual interception path. An unmatched route, opaque HTTPS or a different SLIM node is not
silently counted as covered. Agent-to-LLM HTTPS is outside the AgentBridge boundary. OpenShell
coverage is limited to HTTP/1.x requests its supervisor terminates, parses and selects for middleware;
HTTP/2/gRPC (including SLIM), WebSocket frames, `tls: skip` and opaque TLS are excluded. Containment
constrains reach but does not mediate or add to the coverage numerator.

CF submissions are reference-only; the application trace/span pair is published and consumed
under ADR 0036. On 2026-10-28 Rafael confirmed pre-decision evidence and exact call/session
binding as proven (`2my.4`, `3aam` closed). Production release qualification remains separate;
ADR 0033 is superseded by ADR 0036 (recorded 2026-10-29). Direct CFN delivery is best effort,
not guaranteed complete durable evidence.
ADR 0041 replaces the former MLS-terminating relay with trusted sender hosts. ADR 0039 records
the historical relay trade; SHADi sender identity, credential custody and MLS guarantees still
need deployment qualification before its later release.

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
5. Preserve one Go core and clear CF/adapter ownership as adapters are added.

## KPIs

| Metric | Definition and target | Scope / status |
|---|---|---|
| Mediation coverage | 100% of independently enumerated supported/configured test items enter mediation; report decision failures separately | MAS-Lab is the validation venue (ADR 0040); NOA replaces the historical SRE scenario (`58t.1` closed). The lab run and MCP/Envoy HTTP item sets remain owed by M8; reported per flavor/protocol (Envoy HTTP; OpenShell A2A/MCP over HTTP/1.x); excludes SHADi/SLIM, groups/hosted mode, HTTP/2, opaque HTTPS and unmatched routes |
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
manifests now satisfy the deployment requirement. ADR 0045 replaces the proxy-owned supervisor with
OpenShell and moves SHADi sender authorization to a later release. No historical commitment is silently deleted; the ADRs retain the rationale and dates.

## Blast Radius

The proxy can deny or delay every configured interaction. Fail-closed CF failure can reduce
availability; fail-open must be explicit and auditable. Audit capture can contain sensitive data,
so bounds/redaction and access control matter. The NOA demos additionally install a scoped
namespace eBPF MCP ingress guard; it provides packet isolation, not CF policy decisions or tracing. Evidence loss and uncovered routes limit claims.
The OpenShell supervisor proxy and our middleware receive raw request content, so both are trusted
components and middleware transport must be authenticated and encrypted. Postponed SHADi sender hosts
handle application plaintext and credentials; identity/MLS and isolation guarantees require deployment evidence. Historical relay termination is recorded in ADR 0039.

## Optionality

Retain the shared Go core, Go/Envoy filter, OpenShell middleware adapter and the Rust SHADi sender
hosts for their later release. Optional containment
adds no mediation coverage. Hosted mode, Cilium, SDK, group mediation and richer dispositions remain
separate investments. Scope changes require an accepted ADR and corresponding Beads/KPI update.

## Outcome / Exit Condition

The accepted December bar is complete only with the committed adapters/protocols, a real CF/CE
integration, explicit allow/block/failure behavior, independently verified upstream effects,
queryable expected evidence in controlled tests, measured latency and an honest coverage narrative.
An integration-profile OpenMic demo is a useful intermediate milestone, not the entire exit condition.
