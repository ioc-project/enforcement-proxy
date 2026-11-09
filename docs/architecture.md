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
    J --> P[Internal mode: debug PostgreSQL]
    P --> B[Local debug audit queries]
```

This is the enforcement/evidence flow. Optional Envoy boundary routes publish completed
proposed-activity spans through OTLP before CF evaluation; external-reference routes retain
application-owned publication. No proxy component implements the CF tracing RPC. [Accepted ADR 0036](decisions/0036-cfn-enforcement-contract-v1.md)
selects the activity trace/span reference, published by CFN on 2026-10-02 and consumed by the proxy.

Audit destinations are configurable through [ADR 0043](decisions/0043-audit-persistence-destinations-and-backend-settings.md):
`AUDIT_PERSISTENCE_MODE` initializes the mediation-core at boot (default CFN), and
`SettingsService` changes its process-local value at runtime. Only `INTERNAL` and
`INTERNAL_AND_CFN` write to PostgreSQL. `CFN` forwards through the published CF-owned
append API and acknowledges committed storage; dual mode requires both destinations. `NONE`/`CFN` need no DB at boot; internal modes initialize
PostgreSQL before activation. Historical reads initialize storage on demand or return unavailable.
Existing audit/flow/metrics reads show internal history only.
The OSS distribution has no proxy frontend. Operators can read and update the active mode
through the settings HTTP/gRPC API; the NOA demo retains its separate application UI.

## Fabric contracts

<a id="two-outbound-contracts"></a>

| Contract | Current state | Ownership |
|---|---|---|
| `ioc.cf.enforcement.v1` | Published and consumed from CF's pinned Go module; blocking `GetDisposition`, reference-only | CF owns schema; proxy owns client |
| `ioc.cf.tracing.v1` | Target; draft on a separate branch, deferred with no date; no emitter on main | CF/proxy agreement required |
| CFN audit persistence | Pinned CF-owned append RPC with committed receipts, bounded journal retries and independent CFN readback qualification | CF owns ingestion/storage; proxy owns delivery |

The proxy has no Cognition Store or trajectory read path, CE registry or direct CE connection.
The internal `ioc.proxy.v1` audit RPC is proxy-owned; the external CFN ingestion API uses CF-owned generated types.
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

The synchronous decision wait is `GetDisposition`: CFN waits for the CE and its OXP context work
before the proxy can apply the disposition. Report this RPC duration separately from local proxy
processing and end-to-end application duration. On 2026-10-28 Rafael confirmed that the proxy adds
no latency and accepted the proxy-local latency concern as resolved. This is owner confirmation,
not a new isolated measurement; existing NOA authorization timings include the decision wait.
Audit delivery is asynchronous and does not gate the decision. The current 2s CF timeout is a
configurable development default, not an agreed p95/p99 objective.

### Cognitive detection belongs to CF/CE

Semantic misalignment, drift, deadlock and degraded coordination are CF/CE policy concerns.
Under ADRs 0012 and 0015, the proxy does not detect these locally, select a CE or turn content
inspection into a policy decision. It sends activity references, applies the returned allow/block
and records the outcome. Static failure posture handles unavailable decisions without evaluating
item semantics. This resolves the ownership discussion `7zk`; selecting and qualifying production
CE scenarios remains `pon`/`58t.3`. No new cognitive detector is implied.

## How the proxy gets in path

| Position | Steering and boundary |
|---|---|
| SHADi sender verifier | Trusted sender host authorizes synchronously, then sends directly to the peer host over SLIM; no middle enforcement relay. Implemented on main; postponed from the December release (ADR 0045) |
| Envoy filter | Explicit inbound/outbound HTTP route table; scoped Istio adoption/injection is implemented and demo-qualified |
| OpenShell supervisor middleware | Experimental v0.1.6 adapter and Docker planner. OpenShell owns sandbox egress and calls the middleware before selected HTTP/1.x requests; allow/deny only. Local real CF/OXP qualification passed on 2026-11-05; not production or release acceptance |
| SDK target | Cooperative in-process interception; no non-bypassability claim |

Only traffic that traverses a supported adapter is mediated. The Go adapters do not implement
TLS/CONNECT interception; OpenShell owns TLS termination for its selected inspected routes.
Configured HTTP mediation is not automatic L9 classification or coverage of opaque HTTPS.
Cross-organization guarantees require qualified identities, credential custody and traffic steering
for the actual deployment (`4fo`, `t5u`, `8gt`). Historical relay/channel admission assumptions
do not establish those guarantees for current SHADi sender hosts or HTTP adapters.

## Components: one core, three implemented adapters

[ADR 0041](decisions/0041-shadi-sender-verifier-replaces-slim-relay.md) keeps the Go
core and Envoy adapter, and selects upstream SHADi Rust hosts for sender authorization.
[ADR 0045](decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md) releases Envoy in December alongside a new OpenShell middleware
adapter and postpones the SHADi adapter, which stays on main, to a later release.
The Rust Proxy-Wasm traceparent extension retains legacy injection and supports
preserve mode for operator-managed Istio chains.

| Component | Evidence in this checkout |
|---|---|
| `backend/internal/core/mediation` | Shared decision/failure-posture/final-record lifecycle |
| `backend/internal/envoy`, `cmd/ioc-sidecar-core` | Implemented Go HTTP filter and Envoy ABI |
| `backend/pkg/cfenforcement` | Published CF client and registered-key allow-list |
| `backend/internal/runtimeconfig`, `internal/auditjournal`, `internal/auditcodec` | Shared configuration, bounded journal queue/RPC delivery and canonical protobuf mapping |
| `backend/cmd/ioc-mediation-core` | Schema owner, gRPC append/read, HTTP audit queries and runtime settings API |
| `backend/internal/shadiverifier`, `cmd/ioc-shadi-verifier` | Private mTLS sender authorization and linked response ingestion, sharing the Go core/journal |
| `crates/ioc-shadi-verifier`, `crates/ioc-shadi-host` | Pinned upstream verifier, direct SLIM hosts and optional sandboxed stdio workers. `ioc-shadi-host` also builds the host binary (`ingress` and `http-executor` roles), image `ioc-scaling-enforcement-proxy-shadi-host` |
| `backend/internal/reconciler`, `backend/internal/operator`, `cmd/ioc-operator` | Shared Docker/Kubernetes identity propagation, generated adapter setup and fenced reconciliation; dated [NOA Minikube evidence](../demos/mini-kube/noa/docs/validation.md) qualifies its earlier demo profile |
| `backend/bpf/mcp_ingress` | Scoped NOA MCP ingress packet guard; one-shot namespace loader and isolated kernel qualification, separate from mediation |
| OpenShell middleware adapter | Experimental Go v0.1.6 middleware and Docker sandbox planner/applier; replaces the proxy-owned supervisor. Local NOA real CF/OXP qualification passed; scope and limits are in the development guide |
| SDK/Cilium | Targets, not implemented adapters |
| `crates/ioc-slim-mcp-host` | Experimental native MCP sender verifier at a pinned public fork revision; reuses the Go authorization/journal path and linked responses. Separate SLIM 2.0 workspace, no SHADi source changes |

The Docker demo also accepts existing canonical YAML for OpenShell without a provisioning
receipt. The controller watches the original input, applies an explicit workload projection and
binds discovered native UUIDs; it does not resolve CFN identities or create a browser sandbox.
Owned bootstrap artifacts keep receipt checks and separate output from external attachment.
The [setup specification](specs/adapter-setup.md#canonical-input-and-native-projections)
describes this extension and its separate local/live evidence boundary.

### Six flavors, five adapter slots — and the arithmetic is deliberate

This historical anchor is retained for existing links. ADR 0007's six-flavor vocabulary is a target
catalog, not a count of implemented data planes. ADR 0021 names AgentBridge, Envoy and supervisor
adapters; ADR 0045 fills the supervisor slot with OpenShell middleware. Cilium and SDK are future slots. eBPF is not a mediation adapter. The NOA
MCP ingress guard uses it for packet isolation; external tracing signals remain a future integration. New documentation should name a concrete adapter and its evidence
rather than infer capabilities from the flavor count.

## Operating models: white-box and black-box

White-box applications supply instrumentation; black-box deployments do not require that
instrumentation. The [local OXP demos](../demos/docker-compose/noa/README.md) previously demonstrated bounded
white-box publication: the restored NOA SHADi fixture used the OTel SDK to export proposed
ingress activity before interception. That publisher and the CE profile that retrieved it were removed on 2026-10-14: both NOA adapters now send
references only (including the registered `ioc.observe.session_id` key, ADR 0042). The single Demo CE
resolves content-rule evidence from realtime events, its Observe inbox and eligible OXP session/span
context. Evidence kinds are selected per rule in the JSON configuration. The session ID is
sender-asserted at the proxy boundary; the proxy does not validate it through OXP reads.
Rafael confirmed pre-decision evidence and exact call/session binding as proven on 2026-10-28
(`2my.4`, `3aam` closed); this is owner-confirmed qualification, not a new run in this review.
AgentBridge backend-owned black-box publication and full activity trace export remain unimplemented;
these demos do not compare both trace-production paths or prove that arbitrary third-party agents
can be mediated without changes. State the actual configuration change and supported traffic instead.

## Deployment environments: constraints and degradation modes

### eBPF: scoped MCP packet isolation

The NOA demos include a [MCP ingress guard](../backend/bpf/mcp_ingress/README.md),
adding a one-shot namespace loader to the historical packaging boundary in ADR 0018.
It attaches a map-free tc ingress program to the receiver's external interfaces before
applications start. Compose uses an unprivileged namespace anchor; Kubernetes uses an
init container. Only the loader receives `BPF` and `NET_ADMIN`, with root and unconfined
seccomp/AppArmor. It exits after attachment; applications drop all capabilities.

The backend binds `127.0.0.1:8001` beside the trusted Envoy gateway or native MCP
receiver. The guard rejects external TCP/8001, IPv6, VLAN frames, IPv4 fragments and
IPv4 options. Other supported IPv4 traffic remains available. Loader failure prevents
receiver/backend startup. This is required by the NOA demo packaging, not by the
shared mediation core. No host loader, tracing propagator or DaemonSet is installed.

The isolated Docker kernel run is recorded in
`integration-results/mcp-ingress-guard-20261027/evidence.json`: direct wildcard-backend
access failed after attachment, loopback and receiver access remained available, an
unprivileged detach failed, and application restart retained the guard. This is not
live NOA/CF qualification. The later guard/trace-bridge and 2026-10-28 review-fix runs are separately recorded in
the [NOA validation guide](../demos/mini-kube/noa/docs/validation.md); earlier runs do not qualify later changes.
The guard does not inspect MCP content or apply CF dispositions. Node administrators,
compromise of the trusted receiver and unrelated egress remain outside this boundary.

### 1. AgentBridge — SLIM *(the default flavor)*

**December delivery ([ADR 0045](decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md)):** AgentBridge agents run in OpenShell sandboxes, and the
OpenShell middleware adapter ([§3](#3-container-runtime--openshell-supervisor-middleware-non-kubernetes))
authorizes their A2A and MCP calls over HTTP/1.x. SLIM transport enforcement is not in the December
release. The SHADi implementation below remains on main and is postponed to a later release.

The SHADi implementation uses trusted sender hosts with upstream SHADi `AgentVerifier`,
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
Native MCP relay enforcement is retired; main includes an experimental
`tools/call` sender verifier through the same Go endpoint and CF client. It pins
the unmerged public MCP transport extension at `39f0b849fa71b7beb124f762a75414010f180087`.
There is no MCP receiver gate or universal non-bypassability/production MLS claim.

The [Docker NOA demo](../demos/docker-compose/noa/README.md) runs the published
`noa-trip-planner-a2a` application through its execution and transport wrappers.
Both adapters retain `noa` as caller and `noa-moderator` as moderator, with one
canonical MAS, owner identity artifact and logical CE policy across switches.
The Envoy caller forwards HTTP ingress without mediation. The ADR0044 controller derives an internal outbound gateway, routes, clusters
and `mediation.outbound` specification from native A2A/MCP/LLM connections and
canonical owner identities. There is no Envoy ingress listener or published MAS API port in this profile.
Native AGNTCY Observe exports to the OXP Collector; the demo CE receives normalized events.
The [Demo CE](https://github.com/cisco-eti/ioc-scale-cf-demo-ce/tree/main/demo-ce), derived from the former Fake CE, implements the current
CF-owned RPC, health registration, bounded native callbacks and Cognition Store
read/write. It evaluates the configured MAS and literal source/destination rules, then resolves
the evidence kind selected by each content rule from pre-call events and eligible session/span
context. Required context it cannot obtain is a `MISSING_CONTEXT` denial. It does not infer
native session IDs from trace IDs or claim complete semantic context. Explicit demo provisioning captures the exact canonical MAS, agent and MCP IDs,
renders CE identity rules and associates the registered CE with that MAS.
`make demo ... bootstrap=no` leaves onboarding and CE association to the owner;
`attach identity=/absolute/identities.yaml` requires the complete canonical artifact.
The runtime controller never resolves identities through the CFN registry. Docker
and Kubernetes use independent native setup inputs with generated adapter configuration.
The [current local-image qualification](../demos/mini-kube/noa/docs/validation.md)
records real CF/OXP Compose Envoy/SHADi verification, renamed mediation-core live
settings/lifecycle evidence, and Minikube Envoy/SHADi enforcement, native MCP,
settings/lifecycle and measured broker-restart recovery. It separates persisted OXP
normalization/embeddings from unqualified semantic analysis and preserves earlier
failed context-availability checks. Envoy and the UI publish no OXP evidence.

See [sender contract](specs/shadi-verifier.md) and
[ADR 0041](decisions/0041-shadi-sender-verifier-replaces-slim-relay.md).
The old relay runtime and exclusive CI/dependencies were removed after the
[real CF/OXP demo qualification](../demos/docker-compose/noa/README.md) passed on 2026-10-08.

### 2. Kubernetes — sidecar + Envoy filter, enriched by eBPF signal where the cluster produces it

The Go shared library loads through `envoy.filters.http.golang` before the router.
Standalone legacy chains retain optional Rust Wasm/Go generation of missing traceparent.
Operator-managed Istio chains use preserve-mode Wasm followed by a native header-mutation
bridge, Go and the router. The bridge supplies the HCM active trace/span IDs to Go for a
request without an original HTTP carrier; Go consumes and strips those internal headers.
The router later injects the tracer's complete carrier, including its actual sampling
flags. No sampled bits are inferred and the original carrier remains unchanged by the
Wasm/Go filters. Protocol-owned Observe activity references remain application-owned.
Configured inbound/outbound routes are mediated; unmatched paths require an Envoy forwarding route. Invalid adapter
configuration fails explicitly. Certificate-bound routes validate downstream certificate URI SANs; destinations
bind to resolved upstream clusters. Operator-managed outbound may explicitly use
the protected local Pod/ServiceAccount binding accepted in the dated ADR 0037
amendment. The [2026-10-29 integrated identity run](specs/enforcement-contract.md#integrated-kubernetes-identity-qualification--2026-10-29)
qualified real admitted Pods, Calico/Istio CNI, authenticated inbound and exact
upstream mesh TLS, individual Pod approvals and both trace directions with CF/
journal fixtures. It does not qualify production CF/CE or secure journal lifecycle. The explicit plaintext local fixture
exception and filter-chain requirements are described in [deployments](../deployments/README.md#http-peer-binding).
The [Helm package](../deployments/helm/ioc-enforcement-proxy/README.md) installs the
canonical identity controller and optional shared audit services. Protected identity ConfigMaps
select exact workload owners and supplied MAS/member IDs. The controller generates native
Istio profiles and per-Pod bindings or trusted SHADi hosts with a per-MAS verifier. Manual
CASA adoption, profile approvals and the Compose-derived Kubernetes gateway are removed from
the supported deployment path. See [automatic setup](specs/adapter-setup.md) for discovery,
credential rotation, physical qualification and bounded runtime gates.

The [existing Compose deployment](../deployments/compose/enforcement-proxy-runtime/README.md)
contains the Docker controller, reusable adapter components and installation environment/identity
templates. The launcher derives its private enrollment descriptor from the native Compose context.
Docker events and periodic full observations reconcile independent MAS projects;
physical replica slots preserve canonical logical IDs and have distinct credentials and startup
receipts. Neither platform reads CFN for discovery. Opaque application TLS remains outside the
current visibility boundary. The NOA Compose and Minikube demos now use this canonical setup
path (PR #367, merged 2026-11-04); see the [demo overview](demos/README.md) for
scenario coverage and qualification evidence.

Isolated qualification on 2026-11-02 used actual adapters and the published CF protocol with an
explicitly controlled test double. It did not establish production CF/CE policy acceptance:

| Run | Verified behavior |
|---|---|
| Public Docker lifecycle, Envoy and SHADi | Ten cases each: native-volume setup, live IDs/configuration, process restart, membership removal, controller restart with durable revision, and stopped-controller retirement after source/env/identity deletion |
| Public Docker MCP, Envoy and native SHADi/SLIM | Seven cases and fourteen calls per adapter; two MAS in one supervisor, exact CF/audit IDs, independent tool effects, journal outage, invalid-leaf isolation, ID/configuration/restart/removal and scoped down |
| Persistent Docker Desktop backing store | 427 atomic renewals in five seconds, zero missing/rollback reads; replacement container read persisted state through the same native mountpoint |
| Kubernetes API/cache/watch/RBAC | Real separate operator/workload namespaces, drift repair and a partial one-of-three rollout remaining unqualified; race-enabled lifecycle passed |
| Native Kubernetes Envoy | Actual Istio/CNI redirect and Go/Wasm filters, allow/block/CF outage, destination-ID changes, individually qualified replicas, lease expiry and fresh recovery |
| Native Kubernetes SHADi | Real Pod credential delivery, private IPC/SLIM/verifier path, allow/block/CF outage, individual replicas, lease expiry/recovery, removal and same-name/new-UID replacement excluding all old Pod grants |

The isolated Kubernetes run also proved enforced NetworkPolicy with an allow/deny/allow control.
Direct receiver application access was refused, and application containers had neither host seeds
nor trusted API tokens. SHADi rollout observations remain explicit: pre-observation gates rejected
without CF/upstream effects; one authorized dispatch had a transport error and zero effects, and
a later independent operation recovered. The failed request was not replayed. `Active` is a fresh
configuration/physical-grant observation, not a promise of future upstream success. Kubernetes
journal persistence and production CF/CE behavior were not qualified by these runs.

The required drivers are [canonical lifecycle](../scripts/integration/canonical_controller_e2e.py)
and [MCP lifecycle](../scripts/integration/canonical_mcp_e2e.py). They write scoped artifact and
effect evidence under ignored `integration-results/`, and clean only their own test resources.
The [setup contract](specs/adapter-setup.md) retains the wider acceptance and coverage boundaries.

### 3. Container Runtime — OpenShell supervisor middleware (non-Kubernetes)

A proxy-owned Go PID-1 supervisor (ADR 0017) will not be built. [ADR 0045](decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md) realizes
this flavor through NVIDIA OpenShell: its supervisor owns the sandbox network namespace and routes
egress through its proxy, and RFC 0009 supervisor egress middleware calls a registered gRPC service
(`openshell.middleware.v1`) before forwarding each admitted HTTP/1.x request. The experimental Go
middleware service reuses the shared CF client, mediation core and journal, returns only allow or
deny, and relies on `on_error: fail_closed`. Block is OpenShell's platform-owned denial of the
request. The adapter and Docker planner/applier have local real CF/OXP qualification, not production
or release acceptance.

**Pinned-contract correction - 2026-11-03:** The development implementation targets official
OpenShell v0.1.6, not the older RFC transport sketch: server TLS plus gateway-signed extension
JWTs authenticate middleware calls; private CA bundles are supported. There is no middleware
mTLS-client support or overlapping signing-key rotation. The separate PRE_RETURN response stream
provides best-effort observations, not receiver execution or guaranteed client delivery.
See the [current pinned specification](specs/openshell-middleware.md).

The [NOA OpenShell development profile](../demos/docker-compose/noa/openshell/README.md) supplies
native moderator/three-specialist/MCP deployment inputs, generated gateway trust and a third
Docker selector. The shared controller owns real sandbox provisioning and UUID/canonical identity
bindings; no Financial clone, additional policy engine or SHADi dependency is introduced. NVIDIA's
native gateway metadata is distinct from the existing shared journal. Browser ingress and distinct
telemetry exports are ungated. Only configured inspected HTTP/1.x A2A sends, MCP tools/call and
model requests are selected; query-bearing targets, HTTP/2/3, gRPC/SLIM, post-upgrade WebSocket,
`tls: skip` and opaque TLS are excluded. The local OpenShell LLM demonstration is outside December's
accepted denominator pending [the Proposed amendment](decisions/0046-proposed-december-llm-http-coverage.md).

On 2026-11-05, the controlled NOA suite passed against real CF/OXP after integration of main
`afb0605`: ten business routes, exact native activity references, independent destination counts,
A2A/MCP/LLM denial, focused concurrent A2A, selected bypass probes and middleware/CF outage/recovery.
The [development guide](../demos/docker-compose/noa/openshell/README.md)
records evidence and the separate real-provider HTTPS positive flow. A burst of two full model
fan-outs hit the existing CF deadline and failed closed; that stress profile is not qualified.
OpenShell placing a hook is not a universal non-bypassability rating or a guaranteed audit channel.

### 4. Kubernetes + Cilium

Deferred target. Whether Cilium mediates or only observes remains an open spike (`-gxf`, `-edg.1`).
No disposition semantics are claimed through Cilium today.

### 5. In-process Interceptor SDK (dev/test only)

Unscheduled cooperative target. It is not a current quickstart and supplies no bypass guarantee.

### Summary: flavor comparison

| Position | Main implementation | Current claim | Remaining proof |
|---|---|---|---|
| Envoy | Yes | Configured visible HTTP; allow/block, journal and scoped Minikube adoption | Production CF/CE and Kubernetes qualification |
| AgentBridge (SHADi) | SHADi sender hosts; experimental native MCP sender | Sender-only A2A authorization and tools-only MCP authorization with linked replies; real CF/OXP demo evidence. Postponed from December | Supported upstream MCP revision (in progress with the maintainers), production identity/security review; no external receiver gate, universal isolation or LLM coverage |
| OpenShell, incl. AgentBridge on OpenShell | Experimental v0.1.6 Go adapter and Docker planner/applier | Local real CF/OXP HTTP/1.x allow/deny and independent effects; accepted December scope A2A/MCP. LLM scope remains Proposed | Release/SLO qualification, upstream change-notice agreement and production identity/security review |
| Cilium / SDK | No | Deferred targets | Design and implementation |
| eBPF | Scoped NOA MCP ingress guard; no mediation adapter | Packet isolation with bounded kernel/demo evidence | Deployment-specific qualification; no content decisions or tracing subsystem |

## Evidence

**Production boundary:** audit records are sent to CFN; the proxy has no production UI or
internal database. PostgreSQL and internal audit-history APIs are local debug
facilities. The implementation includes mode selection, internal debug writes and a CF-owned generated append client. The existing bounded journal acknowledges CFN delivery only after a matching committed receipt.
`hck.3` records completed Envoy/SHADi delivery qualification; `hck.2` remains open for additive
OpenShell audit variants, and `vpf.2` for the qualified production package without local DB/UI. The mediation-core
can remain a journal/forwarding boundary without owning production storage.

The NOA Envoy/SHADi demos default to `INTERNAL_AND_CFN`, preserving local debug history.
Their verification reads exact run records independently from CFN after outage restoration.
OpenShell must explicitly select `INTERNAL` until CFN supports its middleware audit variants;
dual mode retains their local copy but cannot complete remote delivery. The [audit spec](specs/audit-persistence-settings.md#implementation-and-acceptance)
and [demo validation guide](../demos/mini-kube/noa/docs/validation.md)
separate these source checks from historical native runs and pending production qualification.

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
CE orchestration. OXP is a peer without a direct proxy API dependency. This document is the
current architecture reference, supported by the written ADRs and specifications. On 2026-10-28,
Rafael selected it to replace the unavailable slide deck as the project's current reference.
Historical slide-deck attributions in ADRs remain historical provenance, not current dependencies.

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
journal and PostgreSQL, plus the optional operator described above. The
[2026-10-26 local deployment run](../deployments/README.md#local-deployment-validation-2026-10-26)
exercised both Kubernetes adapters and operator adoption/de-adoption with local
ARM64 images and a CF contract fixture. It did not requalify NOA against real CF/OXP.

The [2026-10-29 secure-journal run](../demos/mini-kube/noa/docs/validation.md)
uses actual NOA/CFN/Demo CE/OXP services and separate mTLS journal credentials.
It records writer/server leaf rotation, application/proxy/journal restarts,
all-writer outage/requalification, bounded overflow and observed volatile loss
during rollout. The shared chart's journal server also passed TLS and versioned
Secret rotation without DB/UI in a separate server-only NONE-mode check. These
earlier results predate the PR #360 identity merge. PR #361, merged on 2026-10-29, additionally qualifies
the combined opt-in protected NOA profile: dedicated ServiceAccounts, admitted
Pod UID/IP/hash grants, Calico/Istio CNI, strict specialist mTLS and exact upstream
SANs. Real CF/CE/OXP flows passed ALLOW/BLOCK/CF failure with independent execution
receipts, client/server leaf rotation, an app-only restart and five-writer journal
outage/recovery with all four bindings requalified. The qualification record
separates failed attempts, historical queue-loss tests and current combined
proof. It does not establish production PKI/CF/CE acceptance, universal bypass
resistance, crash durability or CFN audit delivery.

December release qualification (ADR 0035 as amended by ADR 0045) remains
open until a clean installation against real CF and a production CE profile records allow, block,
controlled CF failure, independent upstream counts and expected audit evidence. A CF contract
fixture does not satisfy that qualification.

## Architectural decision records

Use the [ADR index](decisions/README.md) for current status and [decision log](decision-log.md)
for generated pending/decided views. Proposed ADRs are not accepted contracts. Superseded ADRs
remain historical. Factual corrections are dated; substantive reversals get a new ADR.

## Technical risks and blockers

Production CF/CE release compatibility, MLS/identity guarantees, transport-specific coverage and
CFN audit delivery still need qualification. Pre-decision evidence, call/session binding and the
proxy-local latency concern were accepted by Rafael; Area KPI targets remain separate (`j5d`).
Audit delivery follows the accepted
bounded best-effort operational profile in ADR 0029; deployments that require crash-durable evidence
need a separate durable-outbox decision. These do not prevent coding against the published CF
contract with explicitly limited integration fixtures.

ADR 0039 accepted the historical relay MLS termination boundary on the owner's review,
without independent review. ADR 0041 replaces that relay topology; production MLS,
credential custody and bypass guarantees still require deployment evidence.

**Accepted scope (ADR 0045):** Sidecar (Envoy/Kubernetes through explicit manifests), the OpenShell
middleware adapter and AgentBridge A2A/MCP over HTTP/1.x on OpenShell; allow/block and audit evidence.
SHADi sender authorization (ADR 0041) is postponed to a later release. No full trace export is added.
ADR 0030 also requires Envoy traceparent composition. The proxy-owned supervisor is replaced by OpenShell.
OpenShell middleware is a pinned research-preview, HTTP/1.x-only contract. Main authenticates
sandbox identity and denies missing activity references; upstream compatibility/change-notice,
complete live lifecycle and production qualification remain release risks. Scoped automated injection is implemented on main after PR #347 merged on 2026-10-28, with bounded [NOA Minikube evidence](../demos/mini-kube/noa/docs/validation.md);
production qualification remains pending. October's integration demo remains a distinct milestone.

## Repository map

`backend/` owns Go code and audit contracts; `wasm/` the traceparent extension; `deployments/`
containers, Compose and explicit Helm packaging; `scripts/` tooling and opt-in E2E; `sdk/` remains a placeholder.
The proxy frontend and its delivery tooling were removed for OSS on 2026-11-09; the NOA demo UI remains.
`backend/bpf/` groups feature-specific kernel programs and loaders; its current feature is
the [NOA MCP ingress guard](../backend/bpf/mcp_ingress/README.md). See [developer entry point](../README.md).
