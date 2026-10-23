# Architecture

<!-- kind: source -->

The Enforcement Proxy is the in-path enforcement component of the IoC Cognition Fabric.
It calls CF for a disposition and applies it; CF owns policy-engine orchestration and context.
This page describes the current architecture. ADRs preserve decision history; [status](status.md)
and [roadmap](roadmap.md) are reproducible Beads views. **Accepted design is not implementation
or runtime verification.**

## The picture

```mermaid
flowchart LR
    A[Agent] --> T[Transport adapter]
    T --> M[Shared Go mediation core]
    M -->|reference-only GetDisposition| C[CF]
    C --> E[Cognition Engines]
    E --> C
    C -->|Disposition| M
    M -->|allow or explicit denial| T
    T -->|only if allowed| U[Intended peer]
    M -.->|final evidence, asynchronous| J[ioc-mediation-core journal RPC]
    J --> P[PostgreSQL]
    P --> B[HTTP audit queries]
```

This is the enforcement/evidence flow. No current proxy component emits content or traces into
CF ingestion. [Accepted ADR 0036](decisions/0036-cfn-enforcement-contract-v1.md)
selects the activity trace/span reference, published by CFN on 2026-10-02 and consumed by the proxy.

Audit destinations are configurable through [ADR 0043](decisions/0043-audit-persistence-destinations-and-backend-settings.md):
`AUDIT_PERSISTENCE_MODE` initializes the mediation-core at boot (default internal), and
`SettingsService` changes its process-local value at runtime. Only `INTERNAL` and
`INTERNAL_AND_CFN` write to PostgreSQL. CFN audit-ingestion gRPC is pending; selecting
`CFN` currently stores no audit data. `NONE`/`CFN` need no DB at boot; internal modes initialize
PostgreSQL before activation. Historical reads initialize storage on demand or return unavailable.
Existing audit/flow/metrics reads show internal history only.
The frontend Settings page reads and updates the active mode through a sheet form. Its Vite/Nginx
API proxy keeps browser requests on the UI origin; no additional backend CORS is required.

## Two outbound contracts

| Contract | Current state | Ownership |
|---|---|---|
| `ioc.cf.enforcement.v1` | Published and consumed from CF's pinned Go module; blocking `GetDisposition`, reference-only | CF owns schema; proxy owns client |
| `ioc.cf.tracing.v1` | Target; draft on a separate branch, deferred with no date; no emitter on main | CF/proxy agreement required |

The proxy has no Cognition Store or trajectory read path, CE registry or direct CE connection.
The internal `ioc.proxy.v1` audit RPC is proxy-owned and is not a third fabric contract.
Trace identity and Envoy `traceparent` propagation exist without full trace export.

## The disposition loop

1. The adapter selects a configured, visible item and holds it before upstream execution.
2. The Go core submits MAS/source/destination and trace/span references with registered metadata to CF.
   Message bytes are captured locally for audit, not sent in the current CF request.
3. CF returns a disposition within a configured deadline. Its CE work is inside that deadline.
4. The adapter forwards unchanged for `allow`, explicitly denies for `block`, or applies the
   static failure posture when CF fails. Fail-closed is default. Unsupported actions fail explicitly.
5. Envoy records transport completion. SHADi records authorization separately from any later
   host application/reply observation. Both enqueue evidence asynchronously; journal delivery does not gate
   enforcement and may be lost. See [request log](specs/request-log.md).

Whole-message framing does not make SLIM free: receive/decrypt, allocation, serialization, queueing,
CF evaluation and transport all contribute to latency. The current 2s CF timeout is a configurable
development default, not an agreed p95/p99 objective.

## How the proxy gets in path

| Position | Steering and boundary |
|---|---|
| SHADi sender verifier | Trusted sender host authorizes synchronously, then sends directly to the peer host over SLIM; no middle enforcement relay |
| Envoy filter | Explicit inbound/outbound HTTP route table; Kubernetes injection remains to be built |
| Supervisor target | Transparent redirect in the container network namespace; privileges and block mechanism need validation |
| SDK target | Cooperative in-process interception; no non-bypassability claim |

Only traffic that traverses a supported adapter is mediated. TLS/CONNECT interception is out of
scope. Configured HTTP mediation is not automatic L9 classification or coverage of opaque HTTPS.

## Components: one core, two implemented adapters

[ADR 0041](decisions/0041-shadi-sender-verifier-replaces-slim-relay.md) keeps the Go
core and Envoy adapter, and selects upstream SHADi Rust hosts for sender authorization.
The Rust Proxy-Wasm traceparent extension remains unchanged.

| Component | Evidence in this checkout |
|---|---|
| `backend/internal/core/mediation` | Shared decision/failure-posture/final-record lifecycle |
| `backend/internal/envoy`, `cmd/ioc-sidecar-core` | Implemented Go HTTP filter and Envoy ABI |
| `backend/pkg/cfenforcement` | Published CF client and registered-key allow-list |
| `backend/internal/runtimeconfig`, `internal/auditjournal`, `internal/auditcodec` | Shared configuration, bounded journal queue/RPC delivery and canonical protobuf mapping |
| `backend/cmd/ioc-mediation-core` | Schema owner, gRPC append/read, HTTP audit queries and runtime settings API |
| `backend/internal/shadiverifier`, `cmd/ioc-shadi-verifier` | Private mTLS sender authorization and linked response ingestion, sharing the Go core/journal |
| `crates/ioc-shadi-verifier`, `crates/ioc-shadi-host` | Pinned upstream verifier, direct SLIM hosts and optional sandboxed stdio workers. `ioc-shadi-host` also builds the host binary (`ingress` and `http-executor` roles), image `ioc-scaling-enforcement-proxy-shadi-host` |
| `crates/ioc-slim-mcp-host` | Experimental native MCP sender verifier at a pinned public fork revision; reuses the Go authorization/journal path and linked responses. Separate SLIM 2.0 workspace, no SHADi source changes |
| Supervisor/operator/SDK/Cilium | Targets, not implemented adapters in main |

### Six flavors, five adapter slots — and the arithmetic is deliberate

This historical anchor is retained for existing links. ADR 0007's six-flavor vocabulary is a target
catalog, not a count of implemented data planes. ADR 0021 names AgentBridge, Envoy and supervisor
adapters; Cilium and SDK are future slots. eBPF has no established mediation adapter and is only a
possible supporting signal. New documentation should name a concrete adapter and its evidence
rather than infer capabilities from the flavor count.

## Operating models: white-box and black-box

White-box applications supply instrumentation; black-box deployments do not require that
instrumentation. The [local OXP demos](../demos/docker-compose/noa/README.md) previously demonstrated bounded
white-box publication: the restored NOA SHADi fixture used the OTel SDK to export proposed
ingress activity before interception. That publisher and the CE profile that retrieved it were removed on 2026-10-14: both NOA adapters now send
references only (including the registered `ioc.observe.session_id` key, ADR 0042). The single Demo CE
resolves content-rule evidence from realtime events, its Observe inbox and eligible OXP session/span
context. Evidence kinds are selected per rule in the JSON configuration. The session ID is
sender-asserted and unconfirmed.
AgentBridge backend-owned black-box publication and full activity trace export remain unimplemented;
these demos do not compare both trace-production paths or prove that arbitrary third-party agents
can be mediated without changes. State the actual configuration change and supported traffic instead.

## Deployment environments: constraints and degradation modes

### eBPF: an addition, never a requirement

The proxy ships no privileged eBPF loader or propagator DaemonSet (ADR 0018). Existing external
signals may enrich future correlation; they do not apply dispositions.

### 1. AgentBridge — SLIM *(the default flavor)*

The default flavor now uses trusted sender hosts with upstream SHADi `AgentVerifier`,
pinned to unmodified commit `9d7d3b166d5c88f033951ba0dca913c49422b75f`. Before invoking
A2A transport, the host submits references to the Go authorization endpoint over mTLS.
The shared core calls CF; only explicit allow permits sending. Hosts communicate
directly over SLIM, without an intermediate enforcement endpoint terminating sessions.

Sender transports retain per-peer SLIM connections and prepare configured outgoing
peers before readiness; every message still receives a fresh authorization gate.

The destination verifies its DID, the sender signature and configured membership.
There is **no external receiver authorization gate**. Sender replies/errors are linked
observations, not receiver gates or proof that every operation executed. The protected
activity and active send span remain distinct. The custom NOA messenger publishes
its native SDK pre-call event before authorization and forwards its ID through the
same registered CF extra as Envoy. Demo-owned OXP publication precedes
authorization; reusable enforcement does not publish content or query OXP.

NOA retains narrower, explicit demo boundaries. LLM operations remain ungoverned.
Native MCP relay enforcement is retired; this branch adds an experimental
`tools/call` sender verifier through the same Go endpoint and CF client. It pins
the unmerged public MCP transport extension at `39f0b849fa71b7beb124f762a75414010f180087`.
There is no MCP receiver gate or universal non-bypassability/production MLS claim.

The [NOA demo](../demos/docker-compose/noa/README.md) builds one upstream
`noa-trip-planner-a2a` MAS and uses native `main`/`mcp-server` entrypoints.
Its UI calls the MAS directly. A centralized internal mTLS listener on `8444`
selects `mediation.outbound` for six A2A, six MCP and four LLM routes emitted by
the MAS. There is no Envoy ingress listener or published MAS API port in this profile.
Native AGNTCY Observe exports to the OXP Collector; the demo CE receives normalized events.
The [Demo CE](https://github.com/cisco-eti/ioc-scale-cf-demo-ce/tree/main/demo-ce), derived from the former Fake CE, implements the current
CF-owned RPC, health registration, bounded native callbacks and Cognition Store
read/write. It evaluates the configured MAS and literal source/destination rules, then resolves
the evidence kind selected by each content rule from pre-call events and eligible session/span
context. Required context it cannot obtain is a `MISSING_CONTEXT` denial. It does not infer
native session IDs from trace IDs or claim complete semantic context. The NOA Envoy overlay
selects this service directly, and bootstrap associates its unique address with the MAS
(`make demo ... bootstrap=no` leaves the MAS and that association to the CFN UI, then `attach mas_id=<uuid>`
binds the proxy to the MAS; the launcher still binds the workspace to the CFN).
The latest 2026-10-12 native flow passed with 230 Observe spans; 48 controlled
ALLOW/BLOCK/CF-outage cases passed across the 16 routes, with independent
destination evidence and zero journal loss/failure/pending delivery.
Those runs preceded the `ioc-mediation-core` service/image rename in `427e799`.
The renamed image has build/unit/configuration validation; live redeployment
remains unqualified. Envoy and the UI publish no OXP evidence.
See [current coverage and qualification](../demos/docker-compose/noa/README.md).

See [sender contract](specs/shadi-verifier.md) and
[ADR 0041](decisions/0041-shadi-sender-verifier-replaces-slim-relay.md).
The old relay runtime and exclusive CI/dependencies were removed after the
[real CF/OXP demo qualification](../demos/docker-compose/noa/README.md) passed on 2026-10-08.

### 2. Kubernetes — sidecar + Envoy filter, enriched by eBPF signal where the cluster produces it

The Go shared library loads through `envoy.filters.http.golang` before the router. A Rust
Proxy-Wasm filter creates a missing traceparent. Both are composed in the local Compose runtime.
Configured inbound/outbound routes are mediated; unmatched paths require an Envoy forwarding route. Invalid adapter
configuration fails explicitly. Configured sources bind to validated downstream certificate URI
SANs, and destinations bind to resolved upstream clusters. The explicit plaintext local fixture
exception and filter-chain requirements are described in [deployments](../deployments/README.md#http-peer-binding).
The [explicit Helm package](../deployments/helm/ioc-enforcement-proxy/README.md) includes
Go/Wasm init containers, optional same-pod application composition, mediation-core mTLS journal and
PostgreSQL. Kubernetes injection, discovery and production qualification remain work. Opaque application TLS is outside the current visibility boundary.

### 3. Container Runtime + Supervisor adapter (non-Kubernetes)

A Go PID-1 supervisor with transparent network-namespace redirect is accepted design (ADR 0017),
but deferred without a date under ADR 0035. Re-entry requires a named adopter and validated
implementation with an explicit capacity/scope decision.
A refused listener is not an explicit application-level denial. The transport-native block form
remains unspecified (`-x8v`), and no runtime implementation is established here. Owning PID 1
alone proves neither complete traffic interception nor resistance to a privileged child. A threat
model must cover child capabilities, alternate paths/protocols and encrypted traffic before any
non-bypassability rating. Hosts that refuse required capabilities cannot use this flavor.

### 4. Kubernetes + Cilium

Deferred target. Whether Cilium mediates or only observes remains an open spike (`-gxf`, `-edg.1`).
No disposition semantics are claimed through Cilium today.

### 5. In-process Interceptor SDK (dev/test only)

Unscheduled cooperative target. It is not a current quickstart and supplies no bypass guarantee.

### Summary: flavor comparison

| Position | Main implementation | Current claim | Remaining proof |
|---|---|---|---|
| Envoy | Yes | Configured visible HTTP; allow/block and journal | Production CF/CE qualification, Kubernetes adoption |
| AgentBridge | SHADi sender hosts; experimental native MCP sender | Sender-only A2A authorization and tools-only MCP authorization with linked replies; real CF/OXP demo evidence | Production identity/security review; no external receiver gate, universal isolation or LLM coverage |
| Supervisor | No | Accepted design | Redirect, block form, privilege/threat model |
| Cilium / SDK | No | Deferred targets | Design and implementation |
| eBPF | No adapter | Possible supporting signal | No enforcement claim |

## Evidence

The final record describes the observed item, submitted references, returned disposition, applied
outcome and upstream state. Capture can redact or omit bytes. CF currently provides neither a
reason nor deciding-CE identity; absence must not be replaced by invented values. The bounded
journal is best effort, including for blocks. Independent upstream counters are required in
acceptance tests; the proxy's own `NOT_CALLED` field is not independent proof.

SHADi authorization records instead describe a completed decision: applied outcome and
upstream invocation remain unknown. Dedicated response records link to the authorization,
capture bounded/redacted replies, and do not inflate decision metrics. Historical records
and the stricter Envoy/relay final-record semantics remain readable and unchanged.

## Where the tier ladder fits

Analytics reads; Active interacts without enforcement; Enforcing can change execution through an
in-path proxy. CF owns these tiers. The proxy implements the enforcement mechanism and does not
implement the other tiers. [Contract details](specs/enforcement-contract.md#the-three-tiers).

## Alignment to the BHAG architecture

The project belongs to Cognition Fabric for Scaling within IoC. CF owns trajectories, store and
CE orchestration. OXP is a peer without a direct proxy API dependency. Historical references to
`specs/architecture.pptx` are not a current source: that artifact is absent from this checkout.
The written ADRs and specifications are the available local record.

## Progress against architecture

The 2026-10-07 sender integration test rebuilt the host and Go adapter and exercised real
direct SLIM, mTLS, mediation-core and PostgreSQL with a CF contract fixture: nine allowed sends
executed once each, block and CF outage executed zero times, and eight concurrent calls
preserved distinct activity/send identities and linked replies.
These controlled results use a fixture, not real CF/OXP/LLM. Reproduce with
`make shadi-integration`; evidence is under `integration-results/shadi-verifier/`.

The shared core and both adapters have reproducible controlled integration gates
through `make integration-test`: PostgreSQL persistence, real Envoy TLS/route binding,
SHADi/direct SLIM and Envoy Go + Wasm through the mediation-core journal RPC to PostgreSQL.
Required suites reject skipped tests. Trusted CI requires these gates before image publication;
external fork PRs cannot run jobs that need the private CF module credential.

The 2026-10-08 post-cleanup composed regression used rebuilt current-source Go filter and fixture images
and verified seven exact final records. Connected upstream reset/timeout requests remained
`attempted`; real upstream 200 and 503 responses were `completed`. The binding requires Envoy
router `via_upstream` response provenance at end-of-stream; connection establishment alone is
insufficient. Independent counts showed one upstream call per allowed request, zero for
block/CF-failure requests, and zero observed journal drops/failures with an empty queue. Its CF implementation is a published-contract
test fixture. These results do not establish production
CF/CE, network MLS or Kubernetes qualification. Per-request
latency is recorded without inferring an SLO from seven samples. Reproduction and evidence artifacts
are described in [deployment validation](../deployments/README.md) and [integration tooling](../scripts/README.md).

Real CF remains a separately configured opt-in smoke test. The reference demo harness is maintained
separately; its availability alone does not establish a successful deployed release run.

The [explicit Kubernetes chart](../deployments/helm/ioc-enforcement-proxy/README.md) renders Envoy
with Go/Wasm init containers, optional same-pod application composition, the mTLS mediation-core
journal and PostgreSQL. Offline chart validation passes. ADR 0035 runtime qualification remains
open until a clean installation against real CF and a production CE profile records allow, block,
controlled CF failure, independent upstream counts and expected audit evidence. A CF contract
fixture does not satisfy that qualification.

## Architectural decision records

Use the [ADR index](decisions/README.md) for current status and [decision log](decision-log.md)
for generated pending/decided views. Proposed ADRs are not accepted contracts. Superseded ADRs
remain historical. Factual corrections are dated; substantive reversals get a new ADR.

## Technical risks and blockers

The content/identity path to CF, production MLS guarantees, identity qualification, latency budget and
transport-specific coverage need resolution or evidence. Audit delivery follows the accepted
bounded best-effort operational profile in ADR 0029; deployments that require crash-durable evidence
need a separate durable-outbox decision. These do not prevent coding against the published CF
contract with explicitly limited integration fixtures.

ADR 0039 accepted the historical relay MLS termination boundary on the owner's review,
without independent review. ADR 0041 replaces that relay topology; production MLS,
credential custody and bypass guarantees still require deployment evidence.

**Accepted scope amendment (ADR 0041):** AgentBridge point-to-point A2A sender authorization,
plus Envoy/Kubernetes through explicit manifests; allow/block and audit evidence. Native MCP
relay enforcement is no longer part of the replacement. No full trace export is added.
ADR 0030 also requires Envoy traceparent composition. Supervisor and automated injection are
deferred without dates. October's integration demo remains a distinct milestone.

## Repository map

`backend/` owns Go code and audit contracts; `wasm/` the traceparent extension; `deployments/`
containers, Compose and explicit Helm packaging; `scripts/` tooling and opt-in E2E; `frontend/` is the mediation-core-backed explorer and `sdk/` remains a placeholder.
`backend/bpf/` is a retired placeholder. See [developer entry point](../README.md).
