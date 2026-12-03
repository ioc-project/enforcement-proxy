# Architecture

<!-- kind: source -->

IoC Enforcement Proxy is the in-path enforcement component of Cognition Fabric.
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
    M -.->|bounded volatile queue / AppendAuditRecord| C
```

This is the enforcement/evidence flow. Optional Envoy boundary routes publish completed
proposed-activity spans through OTLP before CF evaluation; external-reference routes retain
application-owned publication. No proxy component implements the CF tracing RPC. [Accepted ADR 0036](decisions/0036-cfn-enforcement-contract-v1.md)
selects the activity trace/span reference, published by CFN on 2026-10-02 and consumed by the proxy.

[ADR 0047](decisions/0047-cfn-only-audit-without-proxy-persistence.md) removes proxy persistence:
no frontend, PostgreSQL, BFF, settings/query APIs or proxy-owned protobuf services. Adapters send
records directly to CFN through the same protected connection as enforcement. A bounded volatile
queue retries transient failures and validates committed receipts. Overflow, permanent rejection
and restart can lose evidence; audit availability does not gate enforcement or activation.
The NOA application UI and external CF/SCOPE databases remain outside this removal.

## Fabric contracts

<a id="two-outbound-contracts"></a>

| Contract | Current state | Ownership |
|---|---|---|
| `ioc.cf.enforcement.v1` | Published and consumed from CF's pinned Go module; blocking `GetDisposition`, reference-only | CF owns schema; proxy owns client |
| `ioc.cf.tracing.v1` | Deferred with no date; historical draft PR #294 closed without merge; no emitter on main | CF/proxy agreement required |
| CFN audit persistence | Pinned CF-owned append RPC with committed receipts, bounded adapter retries and independent CFN readback qualification | CF owns ingestion/storage; proxy owns delivery |

The proxy has no Cognition Store or trajectory read path, CE registry or direct CE connection.
The CFN append API uses CF-owned generated types; there is no internal proxy audit RPC.
Trace identity and Envoy `traceparent` propagation exist without full trace export.

## The disposition loop

1. The adapter selects a configured, visible item and holds it before upstream execution.
2. The Go core submits MAS/source/destination and trace/span references with registered metadata to CF.
   Message bytes are captured locally for audit, not sent in the current CF request.
3. CF returns a disposition within a configured deadline. Its CE work is inside that deadline.
4. The adapter forwards unchanged for `allow`, explicitly denies for `block`, or applies the
   static failure posture when CF fails. Fail-closed is default. Unsupported actions fail explicitly.
5. Envoy records transport completion. SHADi and OpenShell record authorization separately from
   later host reply or supervisor response observations. All three enqueue evidence asynchronously; CFN delivery does not gate
   enforcement and may be lost. See [request log](specs/request-log.md).

The synchronous decision wait is `GetDisposition`: CFN waits for the CE and its SCOPE context work
before the proxy can apply the disposition. Report this RPC duration separately from local proxy
processing and end-to-end application duration. On 2026-10-28 Rafael confirmed that the proxy adds
no latency and accepted the proxy-local latency concern as resolved. This is owner confirmation,
not a new isolated measurement; existing NOA authorization timings include the decision wait.
Audit delivery is asynchronous and does not gate the decision. The current 2s CF timeout is a
configurable development default, not an agreed p95/p99 objective.

The opt-in [A2A JSON response gate](decisions/0051-sdk-agent-output-response-authorization.md)
adds a second Envoy disposition loop before response delivery. It buffers headers and
the complete body, preserves the SDK request references, reverses the configured agent
pair and submits `ioc.enforcement.phase=a2a_response` through the same GetDisposition.
Demo CE resolves and evaluates the server's SDK `agent.output` through SCOPE; the proxy
publishes no response content event and performs no SCOPE reads. Request and response
retain separate linked audit IDs but share their SDK anchor span. CFN and SDK remain unchanged.
See the [NOA qualification](../demos/docker-compose/noa/README.md)
for the measured Compose scope and unsupported response profiles. The native Go
encoder does not intercept informational headers: generated HCMs suppress them with
`proxy_100_continue=false`, and native qualification refuses incompatible configuration
before activating a response-enabled runtime. Request-only native profiles retain
their previous behavior; the check uses the actual admitted proxy runtime setting. Because an Istio false MERGE cannot clear its generated true default,
the demo-owned NOA Istiod revision sets `ENABLE_100_CONTINUE_HEADERS=false` at the
source. Other mesh owners enabling response authorization must configure equivalent suppression; the operator does
not mutate shared Istiod settings. The [controlled response barrier regression](decisions/0050-envoy-a2a-json-response-delivery.md#informational-header-correction--2026-11-27),
run through `make integration-response`, passed nine safe cases and detected the
intentional HTTP 103 leak with the current real Envoy binary on 2026-11-27. It uses
controlled CF/Collector/upstream services. Separate [native Minikube qualification](../demos/mini-kube/noa/docs/validation.md)
passed the four response cases at both physical hops, the complete NOA campaign
and CFN/SCOPE outage/recovery. Six final Pods exposed 140 governed HCMs with
informational forwarding disabled. These are bounded local JSON profiles.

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
| Envoy filter | Generated default-deny HTTP policy, Docker per-process isolated bridges and qualified native Istio CNI/TCP/UDP boundary; platform verification is separate from configuration tests (ADR 0048) |
| OpenShell supervisor middleware | Experimental v0.1.6 adapter with Docker and native Kubernetes setup. OpenShell owns sandbox egress and calls the middleware before selected HTTP/1.x requests; allow/deny only. Local real CF/OXP evidence includes Docker and a compatible containerd Kubernetes campaign; not production or release acceptance |
| SDK target | Cooperative in-process interception; no non-bypassability claim |

Only traffic that traverses a supported adapter is mediated. The Go adapters do not implement
TLS/CONNECT interception; OpenShell owns TLS termination for its selected inspected routes.
Configured HTTP mediation is not automatic L9 classification or coverage of opaque HTTPS.
[ADR 0048](decisions/0048-envoy-protected-workloads-deny-network-bypass.md) requires physical
containment for an untrusted adopted agent. SDK URL rewriting or a non-Active status alone is
insufficient. Native opaque HTTPS is blocked rather than claimed as inspected. Explicit provider
TLS origination accepts inspected HTTP in the protected Pod path and generates verified upstream
TLS through administrator-declared ServiceEntry/DestinationRule resources; active cluster and
SDS root qualification precede business admission. Explicit operational
capabilities and trusted public ingress remain outside business CF; legacy pass-through profiles
carry no containment guarantee. [ADR 0049](decisions/0049-native-node-guard-and-proxy-startup-fencing.md)
adds a chained CNI, signed physical startup receipts and closed proxy-instance kernel gates to the
new native profile. Native SHADi uses IPC-only application networking and separate trusted-host
UID/credential custody; direct provider/activity HTTP requires a trusted mediator. Legacy Docker
SHADi remains cooperative. The [node guard guide](../deployments/node-guard/README.md) separates
source/kernel fixture evidence from pending platform qualification.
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
| `backend/internal/adapters/envoy`, `cmd/ioc-sidecar-core` | Implemented Go HTTP filter and Envoy ABI |
| `backend/pkg/cfenforcement` | Published CF client and registered-key allow-list |
| `backend/internal/runtimeconfig`, `internal/auditdelivery`, `internal/auditcodec` | Shared configuration, bounded volatile queue/direct CFN delivery and canonical protobuf mapping |
| `backend/internal/adapters/shadi`, `cmd/ioc-shadi-verifier` | Private mTLS sender authorization and linked response ingestion, sharing the Go core/direct CFN delivery |
| `crates/ioc-shadi-verifier`, `crates/ioc-shadi-host` | Pinned upstream verifier, direct SLIM hosts and optional sandboxed stdio workers. `ioc-shadi-host` also builds the host binary (`ingress` and `http-executor` roles), image `ioc-shadi-host` |
| `backend/internal/reconciler`, `backend/internal/operator`, `cmd/ioc-operator` | Shared Docker/Kubernetes identity propagation, generated adapter setup and fenced reconciliation; dated [NOA Minikube evidence](../demos/mini-kube/noa/docs/validation.md) qualifies its earlier demo profile |
| `deployments/docker/Dockerfile.ioc-envoy-runtime` | Native Envoy runtime image based on Istio, with supervised startup and node-guard integration; published as `ioc-envoy-runtime` |
| `backend/bpf/mcp_ingress` | Scoped NOA MCP ingress packet guard; one-shot namespace loader and isolated kernel qualification, separate from mediation |
| OpenShell middleware adapter | Experimental Go v0.1.6 middleware, Docker planner/applier and native Kubernetes operator using Agent Sandbox. Local NOA CF/OXP evidence and the [Kubernetes driver qualification](../deployments/helm/ioc-enforcement-proxy/operator.md#native-qualification-2026-11-10) have separate scopes |
| `cli/` | Generic `ioc-scaling` CLI/Python API, canonical MAS registration or existing identities, optional CF/SCOPE/CE deployment, bundled Compose/Helm resources; [setup guide](../cli/README.md) |
| SDK/Cilium | Targets, not implemented adapters |
| `crates/ioc-slim-mcp-host` | Experimental native MCP sender verifier at a pinned public fork revision; reuses the Go authorization/CFN delivery path and linked responses. Separate SLIM 2.0 workspace, no SHADi source changes |

The managed deployment recipes follow CF #139: SCOPE's CF integration API at
`ioc-analytics-api`, normalization only, and an OTLP event exporter. Demo callbacks
remain enabled; the standalone CLI starts with no callback rules. Persistent
storage identities and the RabbitMQ `claris` contract are preserved. The
[dependency guide](dependencies.md#scope-cognition-fabric-integration) owns version
selectors, compatibility aliases and migration steps. This configuration update
does not requalify the historical live runs recorded below.

The [2026-11-13 native NOA campaign](../demos/mini-kube/noa/docs/validation.md) records real CF/OXP bootstrap, existing-ID attachment and identity replacement for Envoy, SHADi and the generic Kubernetes OpenShell backend, with adapter-specific coverage limits.

The [public NOA Minikube launcher](../demos/mini-kube/noa/README.md) now implements
`make demo name=noa adapter=openshell infra=mini-kube` for `up`, `attach`, `verify`,
focused `mcp-verify` and `down`. It retains the six-role canonical owner artifact,
projects the moderator, three specialists and MCP server into five native sandboxes,
and leaves the `noa` caller as routing-only ingress. It requires a compatible
containerd/Strict profile, pinned Agent Sandbox/OpenShell components and empirically
qualified NetworkPolicy. Full verification requires an independent model receiver
counter and explicit controlled-outage opt-in. The earlier generic backend campaign
does not by itself qualify a new public launcher revision; the validation record
identifies each run's entry point and source revision.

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

## Generic installation helper

The [setup CLI](../cli/README.md) configures owner-supplied MAS workloads with Envoy,
SHADi or OpenShell on Docker Compose or Kubernetes. It uses the same native controller
model through bundled, provenance-pinned resources. The installed package uses published
or prebuilt images without requiring a proxy, CF or application source checkout.

It accepts existing canonical identities or registers a MAS through the management API.
Managed CF analytics and a CE are optional. The bundled platform supports selecting
the [SCOPE Analytics API image](dependencies.md#scope-cognition-fabric-integration).
`platform-up` starts the complete selected platform
without MAS registration or proxy enrollment. CF/SCOPE storage belongs to those services;
including their deployment recipes does not add persistence to the proxy data plane.

The CLI owns installation configuration and lifecycle orchestration. The Go controllers
own generated enforcement resources and reconciliation. MAS application deployment,
NOA/Example MAS launchers and application-specific verification remain separate. Local
package tests and offline manifest rendering are not live enforcement qualification.

## Operating models: white-box and black-box

White-box applications supply instrumentation; black-box deployments do not require that
instrumentation. The [local OXP demos](../demos/docker-compose/noa/README.md) previously demonstrated bounded
white-box publication: the restored NOA SHADi fixture used the OTel SDK to export proposed
ingress activity before interception. That publisher and the CE profile that retrieved it were removed on 2026-10-14: both NOA adapters now send
references only (including the registered `ioc.observe.session_id` key, ADR 0042). The single Demo CE
resolves content-rule evidence from realtime events, its Observe inbox and eligible SCOPE session/span
context. Evidence kinds are selected per rule in the JSON configuration. The session ID is
sender-asserted at the proxy boundary; the proxy does not validate it through SCOPE reads.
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
OpenShell middleware adapter ([§3](#3-container-runtime--openshell-supervisor-middleware))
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
same registered CF extra as Envoy. Demo-owned SCOPE publication precedes
authorization; reusable enforcement does not publish content or query SCOPE.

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
Native AGNTCY Observe exports to the SCOPE Collector; the demo CE receives normalized events.
The [Demo CE](https://github.com/ioc-project/cognition-fabric/tree/main/samples/demo-ce), derived from the former Fake CE, implements the current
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
The [dated local-image qualification](../demos/mini-kube/noa/docs/validation.md)
records real CF/OXP Compose Envoy/SHADi verification and Minikube enforcement,
native MCP and measured broker-restart recovery. Its mediation-core settings and
local audit lifecycle evidence predates their removal under ADR 0047. It separates persisted OXP
normalization/embeddings from unqualified semantic analysis and preserves earlier
failed context-availability checks. Envoy and the UI publish no SCOPE evidence.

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
canonical identity controller; adapters deliver audit records directly to CFN. Protected identity ConfigMaps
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

<a id="3-container-runtime--openshell-supervisor-middleware-non-kubernetes"></a>

### 3. Container Runtime — OpenShell supervisor middleware

A proxy-owned Go PID-1 supervisor (ADR 0017) will not be built. [ADR 0045](decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md) realizes
this flavor through NVIDIA OpenShell: its supervisor owns the sandbox network namespace and routes
egress through its proxy, and RFC 0009 supervisor egress middleware calls a registered gRPC service
(`openshell.middleware.v1`) before forwarding each admitted HTTP/1.x request. The experimental Go
middleware service reuses the shared CF client, mediation core and CFN delivery, returns only allow or
deny, and relies on `on_error: fail_closed`. Block is OpenShell's platform-owned denial of the
request. Docker and native Kubernetes setup have local real CF/OXP evidence, not
production or release acceptance.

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
native gateway metadata is distinct from the CFN audit contract. Browser ingress and distinct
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
The [2026-11-13 generic Kubernetes campaign](../demos/mini-kube/noa/docs/validation.md)
subsequently passed 14 cases per run on a compatible containerd host, including
native full flow, concurrent A2A, content denial, independent MCP/model execution
receipts, selected bypass probes, actual middleware/CFN outages and fresh recovery.
Its source-only identity replacement and persisted CFN readback evidence retain
that campaign's scope. The separate [public OpenShell launcher campaign](../demos/mini-kube/noa/docs/validation.md)
then passed two 14-case verification runs with 136 selected CFN records and a retirement/
reattachment cycle. These native demo runs do not qualify the generic setup CLI or production.
OpenShell placing a hook is not a universal non-bypassability rating or a guaranteed audit channel.

### 4. Kubernetes + Cilium

Deferred target. Whether Cilium mediates or only observes remains an open spike (`-gxf`, `-edg.1`).
No disposition semantics are claimed through Cilium today.

### 5. In-process Interceptor SDK (dev/test only)

Unscheduled cooperative target. It is not a current quickstart and supplies no bypass guarantee.

### Summary: flavor comparison

| Position | Main implementation | Current claim | Remaining proof |
|---|---|---|---|
| Envoy | Yes | Configured visible HTTP; allow/block, CFN audit and scoped Minikube adoption | Production CF/CE and Kubernetes qualification |
| AgentBridge (SHADi) | SHADi sender hosts; experimental native MCP sender | Sender-only A2A authorization and tools-only MCP authorization with linked replies; real CF/OXP demo evidence. Postponed from December | Supported upstream MCP revision (in progress with the maintainers), production identity/security review; no external receiver gate, universal isolation or LLM coverage |
| OpenShell, incl. AgentBridge on OpenShell | Experimental v0.1.6 Go adapter, Docker planner/applier and native Kubernetes operator/public NOA launcher | Local real CF/OXP HTTP/1.x allow/deny and independent effects, including a compatible containerd campaign; accepted December scope A2A/MCP. LLM scope remains Proposed | Release/SLO qualification, upstream change-notice agreement and production identity/security review |
| Cilium / SDK | No | Deferred targets | Design and implementation |
| eBPF | Scoped NOA MCP ingress guard; no mediation adapter | Packet isolation with bounded kernel/demo evidence | Deployment-specific qualification; no content decisions or tracing subsystem |

## Evidence

**Audit boundary:** CFN owns audit storage. Envoy, SHADi and OpenShell enqueue records directly
for CFN append and validate matching committed receipts. The proxy has no debug database or
local history API. Demos read evidence independently from CFN after outage recovery. Current
source checks do not requalify historical live deployments.

The pinned CFN contract includes OpenShell middleware audit variants from CFN PR #78. The
proxy maps their native context, captures and linked responses without claiming receiver execution.
Controlled tests cover direct append. The dated native OpenShell campaign independently
verified persisted CFN records and receiver effects; `hck.2` retains remaining release
qualification, while `hck.1` and `vpf.2` retain production transport/package qualification work. See the
[audit spec](specs/audit-persistence-settings.md#implementation-and-acceptance) and
[demo validation guide](../demos/mini-kube/noa/docs/validation.md).

The final record describes the observed item, submitted references, returned disposition, applied
outcome and upstream state. Capture can redact or omit bytes. CF currently provides neither a
reason nor deciding-CE identity; absence must not be replaced by invented values. The bounded
queue is best effort, including for blocks. Independent upstream counters are required in
acceptance tests; the proxy's own `NOT_CALLED` field is not independent proof.

SHADi authorization records instead describe a completed decision: applied outcome and
upstream invocation remain unspecified. If the [post-CF activation check](specs/shadi-verifier.md#authorization-api)
rejects a held ALLOW, the verifier denies the send while preserving the returned disposition
and `activation_expired_or_replaced` without asserting application or upstream execution.
The dated Docker and Minikube evidence linked from the spec covers controlled file-lease
revocation and independent CFN readback; native sender retirement races and production
qualification remain separate. Dedicated response records link to the authorization,
capture bounded/redacted replies, and do not inflate decision metrics. Historical records
and the stricter Envoy/relay final-record semantics remain readable and unchanged.

## Where the tier ladder fits

Analytics reads; Active interacts without enforcement; Enforcing can change execution through an
in-path proxy. CF owns these tiers. The proxy implements the enforcement mechanism and does not
implement the other tiers. [Contract details](specs/enforcement-contract.md#the-three-tiers).

## Alignment to the IoC architecture

The project is the enforcement component of the IoC Cognition Fabric. CF owns trajectories, store and
CE orchestration. SCOPE is a peer without a direct proxy API dependency. This document is the
current architecture reference, supported by the written ADRs and specifications. On 2026-10-28,
Rafael selected it to replace the unavailable slide deck as the project's current reference.
Historical slide-deck attributions in ADRs remain historical provenance, not current dependencies.

## Progress against architecture

The 2026-10-07 sender integration test rebuilt the host and Go adapter and exercised real
direct SLIM, mTLS, mediation-core and PostgreSQL with a CF contract fixture: nine allowed sends
executed once each, block and CF outage executed zero times, and eight concurrent calls
preserved distinct activity/send identities and linked replies.
These historical results predate ADR 0047 and use a fixture, not real CF/OXP/LLM.
The current `make shadi-integration` harness uses direct CFN audit instead. Historical evidence
is under `integration-results/shadi-verifier/`.

The shared core and all three adapters have reproducible controlled integration gates
through `make integration-test`: CFN append/receipt and bounded delivery checks, real Envoy
TLS/route binding, SHADi/direct SLIM, Envoy Go + Wasm and native OpenShell with direct CFN audit fixture readback.
Required integration suites reject skipped tests. Trusted CI requires these gates
before image publication. CI uses public module resolution; the
[pinned CF revision](specs/enforcement-contract.md#repository-transfer-and-go-module-adoption)
is merged and publicly retrievable.
The private CFN pause and workflow fork exclusions have been removed. The workflow
requires build and controlled integration gates for all PRs; `ci-summary` rejects
skipped mandatory checks. Organization policy still blocks starting fork runs
on the internal repository. The real CF smoke test remains a separate opt-in; see
[CI availability](../scripts/README.md#ci-availability).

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

The [Kubernetes chart](../deployments/helm/ioc-enforcement-proxy/README.md) installs the
controller, which owns generated adapters. It deploys no audit server or PostgreSQL. Protected
installation configuration, signers, receipts and activation state remain necessary control state;
they do not store interaction history. The
[2026-10-26 local deployment run](../deployments/README.md#local-deployment-validation-2026-10-26)
is historical evidence for the earlier topology and does not qualify this removal.

The [2026-10-29 secure-journal run](../demos/mini-kube/noa/docs/validation.md)
used actual NOA/CFN/Demo CE/OXP services and separate mTLS journal credentials.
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
proxy-local latency concern were accepted by Rafael; KPI targets remain separate (`j5d`).
Audit delivery follows the accepted
direct CFN delivery and bounded volatile queue defined in ADR 0047; deployments that require crash-durable evidence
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

`backend/` owns Go code and external contract clients; `wasm/` the traceparent extension; `deployments/`
containers, Compose and explicit Helm packaging; `cli/` the generic setup helper and its bundled resources;
`scripts/` tooling and opt-in E2E; `sdk/` remains a placeholder.
The proxy frontend and its delivery tooling were removed for OSS on 2026-11-09; the NOA demo UI remains.
`backend/bpf/` groups feature-specific kernel programs and loaders; its current feature is
the [NOA MCP ingress guard](../backend/bpf/mcp_ingress/README.md). See [developer entry point](../README.md).
