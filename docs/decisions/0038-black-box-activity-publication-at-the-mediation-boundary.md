# 0038 — Black-box activity publication at the Envoy/Kubernetes boundary

**Status:** Superseded — 2026-12-03. Accepted as an experimental, opt-in profile on
2026-10-29 by Jean, following the proposal of 2026-10-06.

> Retirement — 2026-12-03: [ADR 0050](0050-retire-envoy-boundary-activity-publication.md)
> supersedes this experimental Envoy publisher.

> Implementation update — 2026-10-28: PR #347 merged optional Envoy boundary publication
> into main (`942501b`). `backend/internal/activity` and the boundary coordinator implement
> proposed-activity export before CF evaluation. It does not prove CF/CE readiness. `s36`
> retains the agreement/qualification work; the baseline evidence below is historical.
> See the [current contract](../specs/enforcement-contract.md).
**Scope revised:** 2026-10-07 — Envoy/Kubernetes only. AgentBridge relies on external OTel
instrumentation, including the planned SHADI integration, and does not gain a boundary publisher.
**Amends, for the experimental profile only:** [0036](0036-cfn-enforcement-contract-v1.md)'s
producer/publication path for uninstrumented Envoy workloads, and
[0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md)'s CF-only trace-ingestion
destination for protected boundary activities. This profile publishes
through the deployment's OTLP Collector to OXP and retains CF as the enforcement counterparty.
The prohibition on proxy evidence reads and the application/Observe white-box path remain supported.

**Review ownership:** shared-core/Envoy architecture and proxy API/audit owners, with CF and
Observe/CE agreement on the span schema, evidence scope and bounded lookup during evaluation.
This record adds no CF ingestion RPC or readiness acknowledgement. Tracked by `s36`; `xw9`
carries counterpart alignment.

Beyond the scoped amendments above, this record does not supersede an accepted ADR, schedule
tracing or change a release commitment. In particular, [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md)
and [0035](0035-proposed-delivery-sequencing.md) remain in force.

## Acceptance — 2026-10-29

Jean accepted this record with a narrower scope than full adoption. The boundary publisher
on main is an **experimental, opt-in** Envoy/Kubernetes profile. It is not a supported or
default profile. Acceptance acknowledges the scoped amendments to 0009 and 0036 above, and
only for deployments that explicitly enable the profile. It does not establish the CF/Observe
span schema, producer identity, bounded evidence lookup or readiness semantics, or production
CE qualification; those remain in `s36`. [Acceptance before adoption](#acceptance-before-adoption)
is now the bar for promoting the profile from experimental to supported. Acceptance makes no
December delivery claim: 0024 and 0035 remain in force, the AgentBridge exclusion stands, and
the deferred tracing programme is not resumed.

## Context

Implement black-box activity publication for the Envoy/Kubernetes flavour when applications have
no OTel or Observe instrumentation. The deployment supplies routing, identity and evidence-pipeline
configuration. Application source, SDK dependencies and application
startup instrumentation remain unchanged. A missing application activity carrier is valid input
to this profile; the proxy must create and publish the observed protected activity itself.

The 2026-10-07 scope clarification from Rafael, following alignment with Corentin, identifies
SHADI's planned OTel support as the external instrumentation path for AgentBridge. AgentBridge
therefore retains the existing activity-reference path and does not create a second protected
activity in its A2A or native MCP adapters. This is the deployment direction supplied for this
proposal, not a claim that this repository has implemented or qualified SHADI instrumentation.
External instrumentation owns activity creation/publication; AgentBridge preserves the supplied
activity reference, submits it to CF and applies the disposition.

[0008](0008-white-box-and-black-box-operating-models.md) already permits black-box mediation.
That does not solve pre-decision content publication. [0036](0036-cfn-enforcement-contract-v1.md)
assigns activity creation/publication to application/Observe instrumentation; the proxy preserves
the protected activity reference. A missing HTTP/SLIM traceparent currently produces correlation
IDs, not a published activity. The proxy must not submit a transport wrapper as evidence merely
because it contains syntactically valid IDs.

There are two different no-source-change deployments:

- **Boundary black-box:** the application remains uninstrumented. The trusted mediation boundary
  observes and publishes the held activity within its actual payload-visible coverage.
- **Deployment auto-instrumentation (grey-box):** a launcher or injected runtime instruments the
  application without editing its source. This needs a supported runtime/SDK integration and a
  pre-authorization activity lifecycle; it is not equivalent to an uninstrumented application.

Neither model can reconstruct hidden application reasoning from network traffic. A proposed
tool call alone does not supply CASA's trusted task, LLM selection, tool catalogue, prior results
or authorization lineage. The CE must still evaluate the evidence required by its checks.

### Historical implementation baseline

The baseline for this investigation is proxy commit `3cdd915` (merged PR #327):

- [Shared mediation](../../backend/internal/core/mediation/) submits a reference and applies CF's
  disposition. There is no production pre-decision activity publisher in the core.
- [Envoy](../../backend/internal/adapters/envoy/filter.go) submits the HTTP traceparent pair and retains a
  bounded body prefix. A truncated audit capture is not complete decision evidence. Configured
  HTTP route classification is an operator assertion, not an A2A/MCP semantic parser.
- The demo application-side publisher (a completed proposed SDK span exported to the collector) and
  its span-ID readiness check were removed on 2026-10-14. The NOA demo now sends references only
  and its Fake CE reads the session from OXP; this proposal has no demo implementation.

The [tracing specification](../specs/tracing-contract.md) labels `ioc.cf.tracing.v1` as a deferred
target, with no emitter on main. The existing demo demonstrates the OTLP Collector/OXP path, but
does not qualify boundary publication or bounded CE lookup for delayed evidence. CF/CE waiting
and retry behavior for this profile remains unverified; collector acceptance does not establish it.

## Relationship to existing ADRs

| Record | Scope of this proposal |
|---|---|
| [0008](0008-white-box-and-black-box-operating-models.md) | Preserve support for applications without instrumentation and the thinner boundary-level context. The SDK added here runs in the proxy, not in the workload or a new in-process interceptor flavour. |
| [0009](0009-traces-are-ingested-through-the-cf-tracing-contract.md) | Amend the CF-only ingestion destination for configured Envoy protected boundary activities: publish through OTLP Collector to OXP. OXP/Observe becomes a dependency for this evidence profile. Preserve the prohibition on proxy OXP/store reads and CF decision ownership. No CF ingestion or readiness API is required by this profile. |
| [0036](0036-cfn-enforcement-contract-v1.md) | Permit a boundary-created protected proposal for the configured Envoy black-box profile. Preserve externally produced activity pairs in AgentBridge and white-box Envoy, the published reference-only Enforcement request and CF/CE ownership. Transport/mediation wrappers remain invalid substitutes. |
| [0024](0024-tracing-leaves-december-the-audit-record-is-the-evidence.md) / [0035](0035-proposed-delivery-sequencing.md) | Leave delivery dates and tracing deferral unchanged. Scheduling this ingestion dependency requires explicit scope approval; calling it activity publication does not exempt it from that approval. |
| [0012](0012-the-proxy-only-applies-it-never-decides-locally.md) / [0015](0015-cf-orchestrates-the-cognition-engine-chain-not-the-proxy.md) / [0020](0020-fail-closed-is-the-default-posture.md) | Preserve CF decision ownership and the static failure posture. Define safe prerequisites to forwarding below; do not add local content policy. |
| [0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) / [0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md) | Keep the lifecycle in Go and framing/forwarding in the Envoy adapter. Enable the producer only for Envoy black-box routes; AgentBridge retains its current reference path. The Rust/Wasm extension remains transport traceparent support. |
| [0029](0029-the-audit-journal-is-an-rpc-not-a-shared-database.md) / [0031](0031-slim-addressing-travels-as-registered-extra-keys.md) / [0037](0037-istio-is-the-first-automatic-kubernetes-injection-substrate.md) | Preserve best-effort controller journal, registered content-free Enforcement metadata, and the separately gated deployment/injection architecture. |

Acceptance would change the two named decision scopes above. While this record is Proposed,
their accepted rules remain authoritative. The destination amendment applies to this protected
activity profile in Envoy/Kubernetes; it does not select a replacement for the deferred
general tracing programme. Adoption must update the relevant specifications and dependency record.
The existing CF enforcement wire schema stays unchanged. CE lookup guarantees require counterpart
agreement and runtime qualification; this proposal does not establish deployed support.

## Proposed decision

### 1. Enable boundary publication for Envoy/Kubernetes

Add an Envoy boundary-instrumentation profile using the Go core's mediation lifecycle. The Envoy
adapter supplies the selected HTTP item, authenticated/configured identity envelope and complete
forwarding snapshot. Enable the activity producer/exporter for this profile only; AgentBridge's
A2A/native MCP adapters keep their existing external-reference path. This follows
[0021](0021-the-mediation-adapter-is-the-only-per-flavor-component.md) and
[0030](0030-go-is-the-data-plane-language-rust-is-an-envoy-extension.md).

Select the producer profile in deployment configuration, not from an untrusted caller header.
For the black-box route, the shared core creates one proposed activity for each selected item;
it requires no application span or application-side activity carrier.
For the white-box route, application/Observe instrumentation remains the producer and the proxy
preserves the agreed protected-activity carrier. Do not switch profiles when evidence is missing.
An explicit application-activity carrier inconsistent with a black-box route must produce a
profile validation error, rather than a silent second producer or overwritten application activity.

Use the OTel SDK to create an actual span; do not fabricate a span record from randomly generated
correlation IDs. A valid transport context can be its parent, but its span ID is not the protected
activity ID. Record the boundary service as the instrumentation producer, and the configured
MAS/source/destination as the observed subject; do not impersonate the application's service.
With no incoming transport context, let the SDK create a root trace and activity span. Missing
application OTel never forces the metadata-only fallback or a request to instrument the application.

Complete the proposed span after attaching the frozen input and before publication. Completion
means that the proposal has been observed, not that the operation executed or was authorized.
Execution/response spans and final audit remain separate. Required proposed evidence must not be
lost to sampling or an asynchronous batch interval on the authorization path.

### 2. Publish through the existing OTLP Collector/OXP pipeline

Export the completed protected-activity span through the deployment's OTLP Collector to OXP,
using the Observe-supported schema and authenticated publisher scope. Reuse the existing evidence
pipeline that CEs query. This changes ADR 0009's CF-only ingestion destination for this profile
and ADR 0036's producer rule; it requires acceptance of those amendments before adoption.

The proxy must complete a bounded export to the configured Collector before invoking the existing
reference-only CF `GetDisposition`. Export success confirms Collector acceptance, not OXP query
visibility. CF retains CE selection and orchestration. The selected CE resolves the exact trace/span
pair through its authorized OXP read path and validates the required evidence before deciding.
The proxy gains no OXP REST client, trajectory query, store credential or direct CE connection.

The CE must accommodate delayed ingestion with bounded lookup/retry during evaluation, within
the deadline propagated through CF. An agreed evidence-wait sub-budget must leave time for policy
evaluation and the response. The CE stops retries on cancellation, scope/identity violations or
conflicting evidence. Required evidence still absent after that wait follows ADR 0036's
missing-context BLOCK semantics. Service unavailability and decision-deadline expiry retain their
distinct availability/timeout behavior; they must not become fabricated policy denials.

This proposal requires no new CF publication RPC, readiness acknowledgement or protobuf field.
CF/CE and Observe still need to agree compatible span schema, authenticated scope, lookup timing
and error semantics. Existing bounded wait/retry support is unverified. Collector receipt or SDK
flush cannot substitute for that qualification, and the proxy must not retry a returned BLOCK
to turn a missing-context denial into an eventual ALLOW.

### 3. Freeze, export, then request a disposition

For the new boundary profile, the ordering is:

1. Select a supported visible item; validate route, caller binding, destination and activity profile.
2. Create the activity, finalize any agreed instrumentation metadata, and freeze the complete
   selected input and identity envelope in a private forwarding snapshot.
3. End and export the proposed activity by OTLP; await Collector acceptance within the hold budget.
4. Send reference-only `GetDisposition` with that exact activity trace/span pair and identity envelope.
   CF invokes the selected CE, which performs bounded OXP lookup and evidence validation before
   evaluating policy. Evidence must be available before the decision, not before this RPC begins.
5. Apply allow/block. Forward the frozen representation only for allow, or explicit availability
   fail-open with a degraded record. Cancellation never starts new upstream execution.
6. Finalize the transport outcome and enqueue the normal best-effort journal record.

The activity pair remains nonzero lowercase hex: 32 trace characters and 16 span characters.
The published Enforcement request is unchanged: no body, digest, event ID or `DecisionItem` is
added, including through `extra`. [0031](0031-slim-addressing-travels-as-registered-extra-keys.md)
still governs the registered metadata envelope. CF continues to select and invoke CEs.

Bind the published input to the actual forwarding snapshot, including the intended destination
and relevant protocol fields. A digest is an integrity check, not a substitute for content, trusted
provenance or tenant scope. It belongs to agreed evidence/audit, not the Enforcement payload.
After publication, mutation invalidates the proposal; do not forward a different item under the
old reference. A retry of the same held activity retains its pair, scope and snapshot. A new or
changed activity gets a new proposal; identifiers do not imply exactly-once execution.

### 4. Bound Envoy coverage and preserve external instrumentation

| Adapter/profile | Selected protected input | Required qualification |
|---|---|---|
| Envoy/Kubernetes black-box | Complete configured, payload-visible, bounded non-streaming HTTP request and bound route/peer envelope | Full held body and relevant request metadata, actual filter chain, cancellation and URI-SAN/cluster binding |

AgentBridge remains outside this new publication profile. Its existing explicit A2A
`metadata.observe.traceparent` and MCP `params._meta.traceparent` refer to
the application activity in instrumented profiles. Preserve and validate them; do not replace
them with boundary or transport spans. Protocol instrumentation metadata may only be added under
a pinned, agreed carrier contract, before snapshot/publication, without changing business arguments.

For Envoy boundary instrumentation, an incoming HTTP traceparent remains transport correlation;
the new protected activity is a separate span. Treating that header as an application activity in
an instrumented HTTP profile requires an explicit workload/carrier agreement. A2A/MCP carriers
do not become generic HTTP headers by inference. No new header is allocated by this proposal.
Keep ADR 0003 propagation and ADR 0030 Go/Wasm composition; Wasm does not publish content or decide.

The current Envoy prefix capture must not be reused as complete evidence. Define and qualify a
separate bounded snapshot facility and supported input profile before enabling publication. Do
not turn a journal retention limit into a new policy rule or silently alter existing metadata-only
mediation. Complete-input/profile violations reject explicitly under either failure posture;
classify capacity/service exhaustion at the phase where it occurs. Without a complete valid
snapshot, exhaustion cannot produce an upstream invocation, even in a fail-open deployment.

No coverage is added for opaque TLS/CONNECT, bypass routes, AgentBridge agent-to-LLM HTTPS,
streaming HTTP, supervisor, Cilium or an eBPF loader. Preserve peer binding before evaluation and
before forwarding. Distinct adapters may serve different legs, but each logical mediated item
must have an explicit producer and disposition-application owner; composing adapters must not
accidentally publish or apply twice. An untrusted marker cannot disable mediation.

### 5. Use one bounded hold budget and the accepted failure posture

Configure a total hold budget `B`, a maximum OTLP export sub-budget `P`, and a minimum remaining
CF decision allowance `C`, with `B > 0`, `P > 0`, `C > 0` and `P + C <= B`. Start the hold clock
when the adapter first withholds the selected item from upstream. Snapshot acquisition, export,
connection acquisition, CF/CE OXP lookup, policy evaluation and response validation consume the
same deadline. An earlier caller deadline wins. Cap export by `P` and the remaining hold time minus
`C`; if no decision allowance remains, stop. CF/CE must bound their evidence wait inside the
remaining decision allowance and reserve time to evaluate and respond. Retries never reset these
clocks. Propagate cancellation through export and the existing enforcement call.

The current two-second CF timeout is a development default, not evidence that this whole flow
fits in two seconds. Production values need measured CF/Observe latency and workload input sizes.
No production default or SLO is selected here.

Preserve ADR 0020 and ADR 0036: fail-closed by default; explicit item-blind fail-open only for
availability/timeout failures, with degradation and no claim of validated authorization. Invalid
IDs, identity/authorization failures, unsupported profiles, conflicting evidence and response
contract violations reject under either posture. A CF/CE missing-context or policy BLOCK never
becomes fail-open. Service failure must not be reported as a fabricated CE denial. Agree OTLP
failure classification with Observe and verify CF/CE error behavior using the existing enforcement
contract. Response reason/deciding-CE fields remain separate proposals, not prerequisites or fields
added by this ADR; the proxy records only outcomes exposed by its pinned published contract.

Forwarding requires a complete, admitted, immutable snapshot and a live transport with valid peer
binding. This prerequisite applies to both allow and fail-open; fail-open does not mean forward
whatever prefix has arrived. Apply the following phase rules:

| Failure phase/condition | Upstream behavior |
|---|---|
| Before a complete valid snapshot: receive/parse failure, oversized or unsupported input, buffering timeout or exhausted snapshot capacity | Explicit transport error; no forwarding under either posture. Record the actual input/admission failure and any available correlation; do not invent a full activity or CE verdict. |
| After a complete valid snapshot: OTLP publication or required Collector/CF/CE/OXP service availability failure/timeout | Apply configured fail-closed or explicit fail-open for classified availability/timeout failures. Fail-open forwards only that snapshot, records the failed stage and forfeits validated authorization. |
| Either phase: invalid identity/reference, unauthorized scope, conflicting evidence or contract violation | Reject under either posture; no upstream invocation. |
| Either phase: caller cancellation, transport teardown or peer-binding failure | Stop/deny as appropriate; never resume a destroyed transport or start new forwarding. |
| Valid CF BLOCK, including required semantic context missing | Apply BLOCK; fail-open does not override a disposition. |

This defines admission versus availability failure for the new complete-input profile; it does not
change the existing metadata-only adapter's capture limit or general CF failure posture.

### 6. Record export and decision outcomes in audit

Extend the proxy-owned audit contract to identify the protected activity pair, transport correlation,
instrumentation producer/profile, OTLP export outcome, returned disposition and time consumed.
It must identify the same snapshot/destination used for forwarding while respecting capture/redaction settings.
These are proposed audit additions; the current journal lacks a dedicated activity span field.
Record Collector acceptance as export success; the proxy cannot claim independent OXP readiness.
Do not invent evidence-wait measurements, a deciding CE or reason absent from the current CF response.

ADR 0029's bounded asynchronous journal remains independent of enforcement. No adapter writes
directly to the database, no audit append becomes a readiness gate, and no crash-durability claim
is added. Decision evidence retention/access and journal retention are separate agreements.

## Implementation guidance

The following is the target component design, not shipped APIs or an authorization to start coding.
It applies to uninstrumented Envoy/Kubernetes workloads. Implementers should retain the existing
white-box Envoy and externally instrumented AgentBridge paths and introduce the black-box lifecycle
as a separately configured Envoy profile in the Go core.

### Component boundaries

| Component | Implementation responsibility |
|---|---|
| Envoy snapshot builder | Select and admit the complete supported HTTP request, retain a private forwarding representation and bind it to validated peers. Use full bounded buffering independent of audit capture. |
| Go activity producer (Envoy profile only) | Own the proxy's SDK tracer/provider, create the protected span, attach the frozen input/scope and retain the SDK trace/span pair. Use a process-lifetime provider, not a provider/exporter per request. |
| OTLP activity exporter | Export the completed SDK activity with the Observe-supported input/schema to the deployment Collector within the hold deadline. Await export completion and classify errors. Keep this behind an injectable internal interface for unit tests. |
| Envoy publication lifecycle using the shared Go core | Carry the snapshot, activity reference, deadline and phase through OTLP export, existing CF Enforcement and disposition application for Envoy black-box routes. Start Enforcement only after successful export; preserve the pair and scope. AgentBridge retains its external-reference lifecycle. |
| Existing CF/CE evaluation path (external) | CF invokes the selected CE with the activity reference. The CE performs bounded authorized OXP lookup, validates the exact pair/input and required evidence, then evaluates policy within the propagated deadline. Verify this behavior before rollout. |
| Adapter forwarder/finalizer | Recheck live transport/peer binding, forward the frozen representation once for allow or permitted degradation, and finalize the outcome. |
| Audit codec/journal | Add activity/transport references and stage outcomes to the proxy-owned audit schema; retain the asynchronous controller RPC and existing loss posture. |

The exporter abstraction must distinguish transient export failures from invalid scope, unsupported
profile and malformed evidence. Export the activity built from the same snapshot, pair and scope
used for forwarding and CF submission. Export success means Collector acceptance only. A test
double cannot establish OXP visibility or CE support; a production no-op exporter is invalid.
Partial export rejection must not report success for the protected activity. Qualify exporter
handling of Collector responses, including partial acceptance, before using export completion as
the prerequisite to Enforcement.

Validate the selected profile at startup/configuration load: supported protocol/input bounds,
snapshot resource budget, peer bindings, OTLP endpoint/credentials, adopted Observe schema and pinned
compatible Collector/OXP and CF/CE releases. Deployment qualification must establish bounded CE
lookup; no new CF capability RPC is allocated here. Unsupported or unqualified profiles must fail
configuration validation rather than start under fail-open. After a supported profile starts,
transient publication/CF outages follow the phase rules.

### Envoy request lifecycle without application OTel

1. Resolve a deployment-owned black-box route and start the single hold deadline. Admit the full
   supported item; do not require an application span. Keep transport context as optional parent
   correlation and resolve identities from configured/authenticated peers.
2. Create an SDK `Internal` proposed-activity span in the shared core. Use the SDK-generated span
   ID and inherited or SDK-generated trace ID. Keep transport and protected-activity references
   separate. Sampling of unrelated transport spans must not discard required decision evidence.
3. Finalize any agreed protocol instrumentation metadata before freezing. For the initial black-box
   profile, publication and CF submission use the core's reference; do not require apps to produce
   a carrier or invent a new generic HTTP header. Preserve normal transport propagation. Adding
   downstream activity carriers/causal links requires a pinned protocol agreement and qualification.
4. Freeze the exact forwarding representation and scope. Compute any agreed evidence digest over
   that representation; attach required content and provenance to the proposed span. Do not export
   credentials through captured headers. If safe capture cannot supply the selected evidence profile,
   reject it as unsupported rather than silently publish redacted/truncated policy input.
5. End the proposed span and export through the configured OTLP Collector under the export/hold
   limits. Use bounded synchronous export or a qualified flush path that reports this activity's
   export outcome; merely enqueuing it in a batch is insufficient. Retain the same snapshot/reference
   for publication retries and stop on cancellation. Export success never implies OXP visibility,
   execution or an ALLOW.
6. Call the existing typed CF Enforcement client with the activity pair and registered metadata.
   The selected CE waits for evidence within its agreed sub-budget, validates it and evaluates policy.
   Apply the returned disposition or the phase-specific failure rule. Do not add body/digest fields,
   call CEs directly or evaluate policy in the proxy.
7. For allowed or permitted degraded forwarding, revalidate the actual destination and use the frozen
   snapshot. No post-publication business-argument or destination mutation is allowed. Keep execution
   retries separate from publication/decision retries, then finalize one logical journal record.

### Implementation sequence and verification boundaries

First agree the Observe evidence schema/scope, bounded CE lookup semantics and rollout scope.
Verify the existing CF/CE path supports that behavior without changing its wire schema. Then build
the shared snapshot/activity lifecycle with deterministic exporter doubles and tests for SDK span identity,
snapshot immutability, phase errors, deadlines and cancellation. Integrate the complete-input Envoy
profile with its real buffering/filter chain and Go/Wasm composition. Adapt the audit codec/controller
contract and test finalization. Do not add black-box producers to AgentBridge A2A/native MCP.
Preserve AgentBridge reference handling and Envoy metadata-only/white-box regressions; a later plan
must state the actual order of compatible releases and runtime qualification.

Reuse the demo's SDK-span construction and OTLP export as research evidence. Replace its per-request
provider and demo-only attributes with process-lifetime resources and the adopted Observe schema.
Keep its OXP client and span-ID-only readiness poll out of the production proxy.

## Alternatives considered

**Deployment auto-instrumentation of the workload.** Closest to ADR 0036's existing producer rule
and potentially richer causal context. It is useful where supported, but must demonstrate a
separate proposed activity readable before execution. Existing normal call spans/SDK injection
do not automatically provide that lifecycle or support arbitrary runtimes. It does not meet the
stronger requirement of leaving the workload uninstrumented.

**CF-owned ingestion with a readiness acknowledgement before Enforcement.** Would preserve
ADR 0009's ingestion destination, but requires an adopted CF publication/readiness interface.
The selected OTLP/OXP pipeline reuses the existing evidence path and enforcement RPC. Readiness
validation belongs to CE lookup within evaluation; this profile does not depend on the deferred
`ioc.cf.tracing.v1` emitter.

**OTLP publication plus proxy OXP polling.** Rejected for this proposal: the proxy would gain
evidence-store reads, and the demo's span-ID-only check does not validate exact-pair scope or
complete evidence. The CE owns those reads and checks in the selected flow.

**Wait for ordinary completed spans or final audit.** Rejected: evidence emitted only after
execution cannot authorize that execution. Generating an ID or waiting for collector flush is
not a substitute for CE evidence validation before the decision.

## Acceptance before adoption

Since the 2026-10-29 experimental acceptance, this list is the bar for promoting the profile to
supported. Before that promotion, resolve producer responsibility and the OTLP evidence schema/scope
with Observe. Agree bounded evidence lookup/retry and error semantics with CF/CE owners while
retaining the published `GetDisposition` API. Confirm deployed behavior rather than assuming the
demo OTLP path establishes CE support. Record exact versions, scope/authentication, content
bounds/privacy, error semantics and producer ownership. Approval must acknowledge the change to
ADR 0009's ingestion destination and ADR 0036's producer rule.
The existing `xw9` alignment task is relevant; no counterpart agreement is recorded by this ADR.

Scheduling any ingestion/publication delivery, especially in December, also requires an explicit
scope reconciliation with ADRs 0024/0035. This proposal assigns no delivery date and does not
resurrect the deferred tracing programme or automatic injection. ADR 0037's Istio substrate and
phase-zero Envoy ABI/peer-binding gates remain unchanged.

After approval and a separate implementation plan, qualify the Envoy/Kubernetes publication path
and retain regression coverage for AgentBridge's external-reference path. CE evidence lookup and
retry remain CF/CE responsibilities; this repository owns export, reference delivery and disposition
application. Demonstrate:

- No workload source edits or application-side publisher for the boundary black-box profile;
  state all deployment/repointing changes and the actual interception boundary.
- A real published activity distinct from transport spans, exact raw trace/span binding and
  authenticated scope, including equal span IDs in different traces and concurrent activities.
- Full selected input and destination matching the held/forwarded snapshot; wrong trace,
  changed arguments/destination, ambiguity, truncation and unauthorized scope cannot pass.
- Collector acceptance before `GetDisposition`, and CE-validated evidence before a policy decision
  and authorized upstream execution. Delayed ingestion must exercise bounded CE retry inside the
  same deadline; evidence still missing yields BLOCK. Distinguish that from service unavailability
  and RPC deadline expiry. Sampling, cancellation and retries obey the same budget and phase rules.
- Allow/block and explicit degradation with independent upstream counts, final activity-bearing
  audit and per-stage latency. Fake CE proves integration mechanics, not CASA semantic enforcement.
- No double publication/application in a deliberately composed path, no white-box regression,
  and preservation of Envoy binding and Go/Wasm propagation.

Tests may inspect supported OXP REST/raw storage through authorized test tooling to corroborate
identity and input; that does not introduce a production proxy read dependency. No live deployment
result is claimed here.

## Consequences

- Operators can configure Envoy/Kubernetes protected boundary activities for workloads with no OTel/Observe SDK,
  while instrumented workloads retain their existing producer path. Adoption still requires supported
  steering, visible payloads and authenticated/configured peers; it is not universal interception.
- The shared producer/exporter reuses OTLP Collector/OXP and the existing CF enforcement API.
  This profile adds an Observe/OXP ingestion dependency and requires bounded CE evidence lookup.
  Collector or CF/CE/OXP outages and indexing delay affect hold latency and availability. Qualified
  schema/scope and CE behavior are adoption gates; no new CF publication contract is required.
- Complete snapshots require bounded per-request and aggregate memory/backpressure. Deployments
  need explicit input limits and concurrency/resource budgets. Audit prefix capture cannot pay this
  cost or prove complete evidence; admission failures may reject inputs even with fail-open configured.
- Publishing full decision input creates a privacy/access/retention obligation beyond the redacted
  best-effort journal. CF/Observe and proxy owners must agree supported content, safe metadata,
  authenticated scope and retention before deployment. No raw-secret capture is implied.
- Boundary observation supplies less causal context than application instrumentation. CEs may reject
  a correctly published activity for missing trusted task, LLM selection or authorization lineage.
  Plumbing qualification does not establish CASA policy correctness.
- The Go core and proxy-owned audit schema gain lifecycle/reference fields for the Envoy profile.
  AgentBridge relies on external instrumentation, including planned SHADI OTel, and keeps its
  existing activity-reference path without a second publisher.
  This work does not introduce a CE registry, direct database writes, a durable outbox or an operator
  dependency. Scheduling ingestion work requires separate reconciliation of ADRs 0024/0035.

Basic black-box mediation already has an accepted architecture. This ADR is needed if the project
adds boundary-owned pre-decision activity publication; it is not needed merely to rename the demos
or propagate trace IDs. Keep this record Proposed until the destination/producer amendments,
Observe schema/scope, CF/CE lookup behavior and rollout scope have been resolved.
