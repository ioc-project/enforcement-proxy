# Spec — Enforcement contract

Wire authority: CF-owned
[`api/enforcement/proto/enforcement/v1/enforcement.proto`](https://github.com/ioc-project/cognition-fabric/blob/main/api/enforcement/proto/enforcement/v1/enforcement.proto)
in [`ioc-project/cognition-fabric`](https://github.com/ioc-project/cognition-fabric).
Use CF-generated types. The activity span is published; CF disposition-response enrichment below remains a proposal.

## Envoy A2A JSON response delivery

`A2A_RESPONSE_ENABLED=true` enables a second authorization for admitted SDK-backed
A2A streams. It defaults to false and requires a compatible Demo CE output reader,
not a boundary publisher. [ADR 0051](../decisions/0051-sdk-agent-output-response-authorization.md)
replaces ADR 0050's proxy-generated response evidence without changing CFN protobufs.

The encoder holds headers and the complete JSON object within `MAX_MEDIATED_BODY_BYTES`.
Its independent `A2A_RESPONSE_HOLD_TIMEOUT` begins at response headers and covers body
reception and CF evaluation. `A2A_RESPONSE_MAX_CONCURRENT` bounds held responses separately
from optional request publication (defaults: 5s and 32).
Only an unmodified ALLOW permits delivery, with activation and peer binding checked again
before release. Response handling always fails closed. BLOCK returns a safe JSON-RPC
error with HTTP 403; unsupported media, encoding or trailers return 415, oversized bodies
413, invalid JSON 502, and acquisition timeout 504. No original response headers/body
are released on rejection. SSE/streaming, compression and trailers are unsupported.

Upstream informational headers must also remain private. The native Go bridge does
not invoke the Go response gate for `encode1xxHeaders`, so every governed HTTP
connection manager must have `proxy_100_continue=false` (or its equivalent omitted
false default in an active admin dump). Generated standalone and Istio configurations
set false explicitly. For a response-enabled runtime, native qualification rejects
true or malformed HCM values under either protobuf JSON spelling before granting
or renewing activation. Request-only native deployments are exempt from this added
suppression requirement. The operator reads the setting from the actual admitted
`istio-proxy` container's immutable literal environment; mutable references, unresolved
`envFrom`, duplicates and invalid booleans fail closed. The nodeguard supervisor checks
the inherited setting it passes to its Envoy child after validating the mounted
profile and Pod generation. Neither uses an unrelated controller process setting. An Istio MERGE
of scalar false may leave an inherited true unchanged; such a dump fails qualification
rather than relying on the patch to clear it. The demo-owned NOA Istiod revision
therefore sets `ENABLE_100_CONTINUE_HEADERS=false` to suppress forwarding at the
source. This overrides the true default in
[Istio 1.30.2](https://github.com/istio/istio/blob/1.30.2/pilot/pkg/features/experimental.go).
For response-enabled profiles on an existing control plane outside the demo, its
owner must configure the same safe source behavior; the operator does not mutate shared Istiod settings and refuses
activation while any governed HCM still forwards informational responses.

Standalone qualification checks every generated HCM and binds that bootstrap through
existing immutable artifact verification, protected read-only mounts and exact Envoy
startup arguments. The `protected-http-v2-informational-response-fence` policy revision
changes both input and generation identities so existing Compose installations replace
their old bootstrap through normal reconciliation. Configuration writers remain trusted;
these checks do not promise instantaneous revocation after an arbitrary configuration
change between observations.

The Go ABI permits encoder replies only during an active encode callback/decision.
During body reception, an expired budget is enforced at the next frame or terminal
callback; it does not immediately send a timer-driven reply. Native Envoy route/stream
timeouts must remain finite to terminate a peer that stops sending. The controller's
current Compose routes have a 240s total upstream timeout; the transport qualification
uses 2s. The concurrency slot remains held until rejection or stream destruction.

The response submit reverses source/destination and retains the SDK request trace/span,
`ioc.observe.session_id`, `ioc.observe.event_id`, and `ioc.observe.message_id` (plus fork
when present). `ioc.enforcement.phase=a2a_response` distinguishes it from request authorization.
Missing SDK references fail closed. The CE's `a2a_response_output` selector follows the
exact request/receive/server-handler/agent-completion chain and evaluates SDK `agent.output`.
The proxy neither emits response events nor reads SCOPE. The old CE must not be used with
this mode: it may ignore the phase. Current CE output rules are phase-specific and missing
rules/evidence cannot fall back to request-input or identity-only ALLOW.

The response authorization audit uses `boundary_evidence.phase=response_delivery`,
`upstream_semantics=response_delivery`, `request_audit_record_id`, `request_span_id` and
`request_upstream_invocation`. Its top-level invocation describes attempted/blocked
delivery; the original request record preserves actual specialist execution. Neither an
ALLOW nor an encoder continuation proves that the receiving agent consumed the response.

`make integration-response` runs the real Envoy raw-socket regression with a controlled
response-decision barrier and an unsafe HTTP 103 negative control. The
[dated ADR correction](../decisions/0050-envoy-a2a-json-response-delivery.md#informational-header-correction--2026-11-27)
records its nine safe cases, reproduction and evidence limits. Historical ADR 0050 [native
Minikube qualification](../../demos/mini-kube/noa/docs/validation.md)
passed both request and response gates at the moderator-outbound and
specialist-inbound hops, with unchanged CFN/CE images and restored policy.

## Repository transfer and Go module adoption

The proxy adopts the module rename in [CF PR #135](https://github.com/ioc-project/cognition-fabric/pull/135),
fixed to its merged main commit [`a5d837076975`](https://github.com/ioc-project/cognition-fabric/tree/a5d837076975a657405b51000a800777efa632e9).
At that revision, `api/go.mod`, `cfn/go.mod`, imports and generated protobuf options
use `github.com/ioc-project/cognition-fabric/...`. The enforcement Go package is
`github.com/ioc-project/cognition-fabric/api/enforcement/v1`.

Both API and CFN use that exact revision in [backend/go.mod](../../backend/go.mod),
with downloaded-module checksums in `go.sum`. CFN still requests the unreleased API
version `v1.0.0`; a version-specific replacement maps it to the API pseudo-version
from the same commit. The proxy consumes upstream source and generated types directly,
without locally rewriting the CF modules.

**Adoption status, 2026-11-24:** CF #135 is merged and the repository is public.
Both modules at this main revision were retrieved through `proxy.golang.org` with
the default checksum database, without credentials or private-module exceptions.
CI/container builds use the same public module resolution. This is a pinned commit,
not a released API/CFN version; no private-module token or checksum bypass is needed.

CF owns the module declarations, protobuf options and generated files. The wire package
`ioc.cf.enforcement.v1`, RPC names and message fields are unchanged by this rename.
Live CF qualification remains separate from public module availability and
local module/build checks.

## The three tiers

| Tier | Reads context | Interacts with MAS | Applies enforcement |
|---|---|---|---|
| Analytics | Yes | No | No |
| Active | Yes | Yes, within its capability boundary | No |
| Enforcing | Yes | Yes | Through the in-path proxy |

## The Enforcing-tier exchange

Proxy → CF `GetDisposition` → CF-selected CEs → CF disposition → proxy application.
The proxy neither orchestrates CEs nor reads SCOPE, trajectories or the Cognition Store.
A deterministic external CE is permitted for the integration profile in
[ADR 0034](../decisions/0034-demo-profiles-and-permitted-claims.md), not as proof of semantic enforcement.

## Published contract

`ioc.cf.enforcement.v1.Enforcement/GetDisposition` is the blocking,
reference-only decision call under [ADR 0011](../decisions/0011-enforcement-submit-is-reference-only-blocking-and-proto-first.md).
The same published service also exposes `AppendAuditRecord` for
[direct audit delivery](audit-persistence-settings.md); it is not another decision operation.

| Request field | Meaning |
|---|---|
| `payload.mas_id` | Configured MAS identity |
| `payload.source_agent_id` | Configured/resolved source identity |
| `payload.destination_agent_id` | Intended destination identity |
| `payload.trace_id` | OTel trace ID, paired with `span_id` |
| `payload.span_id` | OTel activity span ID; protobuf field 5 |
| `extra` | Registered flat string metadata; never message content |

The response has `action` and `modify`. Only allow/block are executable; modify/inject and
unknown actions fail explicitly. There is no executable content-modification contract.
All five payload fields are required by CFN. It preserves `span_id` in CE `EvaluateRequest`
field 18. The published module has no reason, deciding-component identity or `GetInfo`.
Its commented `reserved 3` is not an active protobuf reservation.

### Deployment identity source

[ADR 0044](../decisions/0044-automatic-adapter-discovery-and-continuous-reconciliation.md) and the
[adapter setup specification](adapter-setup.md) select deployment-supplied canonical MAS, agent and
MCP server IDs, propagated to workloads and generated adapter configuration. The shared controller implements this flow for
Docker/Compose and Kubernetes with Envoy, SHADi and experimental native OpenShell. The Docker launcher compiles a private
enrollment descriptor from the native Compose context and protected installation environment;
Kubernetes uses protected identity ConfigMaps. Renderers produce Envoy/sidecar, SHADi host/verifier
or native OpenShell configuration, credentials and workload settings from one desired generation. Selected instances
must pass physical qualification and runtime generation gates. There is no manual registry or
static-route deployment fallback. Live qualification of the rebuilt adapters remains separate.
The controller performs no CFN registry read, name/URL resolution or membership validation.
No `GetMASIdentity` or other discovery RPC is requested, and this decision adds no wire fields.

The request has no `workspace_id`. CFN resolves the submitted MAS through its assigned
workspace/configuration snapshot; the proxy adds no workspace lookup or registry read. The inspected CFN handler forwards submitted source/destination references to its CE;
a disposition is not proof of registry membership. The deployer owns ID correctness and must reflect
CFN-only changes/deletions in deployment configuration. The Docker renderer copies a declared MCP
server's exact `mcp_server_id` into `destination_agent_id` with MCP metadata. The deployer supplies
an external provider's canonical ID through the supported connection setting in
`external_destinations`; a caller ID is not a provider fallback. Qualification must establish the
deployed CE's interpretation of these references. Successful protobuf parsing does not establish it.
See the [Docker setup guide](../../deployments/compose/enforcement-proxy-runtime/README.md)
for the deployment workflow and generated adapter specifications,
and [specification index](README.md) for the related adapter contracts.

## Activity-span reference target

[ADR 0036](../decisions/0036-cfn-enforcement-contract-v1.md), amended 2026-10-02, selects
the application OTel pair `(trace_id, span_id)`. CFN published this request extension in
PR #24 on 2026-10-02; the proxy consumes it. CF owns generated types and release compatibility.
Publication and forwarding do not establish SCOPE evidence completeness or a CASA decision.

### Published request and proposed response additions

```proto
message GetDispositionPayload {
  string mas_id = 1;
  string source_agent_id = 2;
  string destination_agent_id = 3;
  string trace_id = 4;
  string span_id = 5; // application activity, not a proxy/transport wrapper
}

message GetDispositionResponse {
  Action action = 1;
  bool modify = 2;
  reserved 3;
  DenialReason denial_reason = 4;
  string reason = 5;
  string deciding_component_identity = 6;
  enum Action {
    ACTION_UNSPECIFIED = 0;
    ACTION_ALLOW = 1;
    ACTION_BLOCK = 2;
    ACTION_MODIFY = 3;
    ACTION_INJECT = 4;
  }
}
enum DenialReason {
  DENIAL_REASON_UNSPECIFIED = 0;
  DENIAL_REASON_DEVIATES_FROM_INTENT = 1;
  DENIAL_REASON_MISSING_CONTEXT = 2;
  DENIAL_REASON_POLICY_VIOLATION = 3;
}
```

The enclosing request retains `extra = 1` and `payload = 2`. No content, digest,
`DecisionItem`, separate `event_id` or response echo fields are introduced.

For target responses, `modify` must be false. Block requires a concrete denial reason;
allow requires the unspecified reason. Every valid disposition identifies its deciding CE
or CF aggregation component. Diagnostic text must not expose content or credentials.
CF preserves the submitted activity reference through CE invocation and correlates the result
to the original RPC; a mismatch is a contract error.

On 2026-10-28 Rafael withdrew the proposed Enforcement `GetInfo` RPC as unnecessary
(`4t7` closed). No capability RPC is requested. Required routes still need a verified
compatible CF release; old or rolling-incompatible endpoints must not silently ignore
the activity span. Release qualification remains tracked under `hck.1`.

### Activity identity and evidence

- Require nonzero lowercase hex IDs: 32 characters for `trace_id`, 16 for `span_id`.
  Legacy arbitrary trace strings belong to a separate metadata-only profile.
- Application/Observe instrumentation owns the instrumented activity span.
  The qualified SHADi provider publishes the retained model request as a separate
  `llm.started` activity with a fresh trusted span before CF authorization.
  Its application carrier remains trace correlation. Each request gets a new
  reference, including retries and replayed carriers.
  MCP uses `params._meta.traceparent`; A2A uses `metadata.observe.traceparent`.
  Verify carriers against pinned protocol/SDK versions.
- Keep activity context separate from HTTP/SLIM transport and proxy mediation spans.
  A differing wrapper is not a replacement activity. Conflicts require a verified relationship
  or rejection; metadata never overrides authenticated peer identity.
- Preserve the pair and identity envelope on retries; use distinct spans for distinct activities.
  These IDs imply neither exactly-once evaluation nor exactly-once execution.
- The CE retrieves evidence through supported SCOPE REST routes within authorized application/session
  scope. A SLIM session ID is not automatically an SCOPE session ID.
- Verify the exact trace/span pair, causal provenance and evidence required by the selected checks.
  [CASA requirements](https://github.com/cisco-eti/ioc-governance-casa-ce/blob/main/docs/requirements.md)
  include trusted task, applicable LLM selection, capabilities, prior facts/results and
  authorization lineage. Cross-trace relationships retain trace-qualified identities.
- For MCP checks, CASA retrieves the tool names, descriptions and parameter schemas presented
  to the LLM through SCOPE, and authoritative definitions from the trusted catalogue, directly or
  through SCOPE with source provenance. Availability and activity correlation still need validation;
  the payload does not duplicate these definitions.
- Evidence must match the final held arguments and destination. Prevent untracked changes after
  publication; timing, session membership or a span locator alone do not establish integrity.
- Required evidence must be queryable before execution and within the decision budget.
  Flush/collector acknowledgement is not a visibility guarantee. Completed-session graphs,
  post-apply audit, sampling and truncated capture cannot substitute for complete live input.

Evidence retention, access, redaction and bounds belong to the application/SCOPE agreement.
This profile introduces no 1 MiB content limit, 300-second retry window or new SCOPE endpoint.

### Local implementation and qualification

The proxy submits the typed span field through Envoy, SHADi and OpenShell without an experimental flag.
MCP `tools/call` and native A2A HTTP routes require their configured protocol carrier as detailed below.
The current SHADi sender requires an explicit activity pair in its private IPC/API input;
its distinct send span must share the activity trace. It does not replace a missing activity
with transport context. See the [sender API](shadi-verifier.md#authorization-api).
Envoy preserves the original HTTP traceparent pair. Operator-managed Istio chains can use
the HCM active trace/span IDs through a trusted native bridge when that HTTP carrier is absent;
the router supplies the full wire carrier later. Standalone legacy generation remains unchanged.
Neither transport fallback establishes application activity evidence; its suitability as the
protected activity needs qualification. Explicit malformed protocol/HTTP carriers and invalid
submitted IDs are rejected under either failure posture. Identity always comes from the configured/resolved route.

#### Supported carrier paths (Envoy)

The Observe SDK writes the carrier to the first of `params`, `message` or the request that has a
`metadata` field, so the proxy inspects the transport payload rather than assuming one shape.
Native carriers are read from the request body only; the Go filter preserves the original HTTP carrier.

| Route `activity_context` | Protocol | Carrier | Optional provenance (`extra`, 0042) |
|---|---|---|---|
| `a2a_observe` | A2A REST `message:send` / `message:stream` | `message.metadata.observe.traceparent` | `message.messageId`, `message.metadata.observe.fork_id`, `message.metadata.observe.session_id` |
| `a2a_observe` | A2A legacy JSON-RPC `message/send` | `params.metadata.observe.traceparent` | `params.message.messageId`, `params.metadata.observe.fork_id`, `params.metadata.observe.session_id` |
| `mcp_observe` | MCP | `params._meta.traceparent` (required for `tools/call`; control traffic may use the existing HTTP transport context) | JSON-RPC `id`, `params._meta.fork_id`, `params._meta["session.id"]` |
| `http` (required for `protocol: llm`) | LLM | HTTP `traceparent`, or HCM active IDs through the operator bridge when absent; LLM bodies carry none | none |

When both A2A shapes carry a carrier they must agree on every field or the request is rejected.
Native Observe traceparent parsing is strict W3C version `00`: lowercase hex, nonzero trace and span IDs. Trace flags
are not an authorization input, so unsampled (`00`) contexts remain usable. Absent, malformed,
truncated, duplicated-key or ambiguous native A2A and MCP `tools/call` carriers are rejected
locally with 403 **under either failure posture**; those activities never fall back to HTTP context
or generated IDs. Their submitted span is the propagated source span. HTTP-reference routes
instead use the original HTTP pair or the explicitly configured Istio transport bridge; that
correlation is not proof of application publication. Not covered by Envoy:
`broadcast_message` bodies and SLIM-A2A transport (conditional in the PoC plan).

The proxy owns reference delivery and disposition application. Application instrumentation,
SCOPE and the selected CE own evidence publication, lookup and decision semantics.
The final audit record preserves the submitted activity pair in dedicated `trace_id` and `span_id` fields.
Historical records may omit `span_id`; an audit UUID remains the retry/deduplication key.

Local MCP tests found normal SDK wire spans absent before execution. An AgentBridge demo
used custom instrumentation to publish a completed proposed span before send and read it through
the current REST API. Aligned live topology also returned pre-execution context.

Neither result qualifies production authorization. The fixture accepted a wrong trace and changed
held arguments; its span lookup did not validate the pair or semantic completeness.
A successful flush still preceded an initial 404. The test's polling budget was not the proxy's
two-second default. No CASA policy or durable authorization lineage was demonstrated.

### Deadline and error handling

One hold budget covers readiness, connection acquisition, CF/CE/SCOPE work and response validation.
Propagate deadlines/cancellation; retries do not restart the budget. Two seconds is the proxy's
current development default, not an agreed production SLO.

| Condition | Target result | Proxy behavior |
|---|---|---|
| CE policy denial | BLOCK + concrete reason + decision source | No forwarding |
| Required evidence missing/stale/conflicting/ambiguous | CF maps CE MISSING_CONTEXT denial to BLOCK | No forwarding |
| Invalid activity IDs or identity | Local validation / INVALID_ARGUMENT | Reject under either posture |
| Unsupported activity-reference profile | FAILED_PRECONDITION / deployment validation | Reject; no legacy fallback |
| Unknown MAS | NOT_FOUND | Reject configuration error |
| Unauthorized caller/evidence scope | UNAUTHENTICATED / PERMISSION_DENIED | Reject |
| Required CF, CE or SCOPE service unavailable | UNAVAILABLE | Configured failure posture; degradation |
| Decision deadline expires | DEADLINE_EXCEEDED | Configured failure posture; degradation |
| Caller canceled | CANCELLED | Stop; no new forwarding |
| Response correlation/contract violation | Local validation / INTERNAL | Reject; no fabricated CE denial |

Fail-closed is default. Explicit availability/timeout fail-open forfeits validated authorization
and records degradation. Validation, authorization and unsupported-profile errors never use it.
A service failure must not be presented as a CE MISSING_CONTEXT verdict.

### Rollout acceptance

Reuse the deployment collector and SCOPE REST API; pin compatible SDK, collector/API schema,
database configuration and image versions. A `latest` tag is not source equivalence.
Deploy a CFN version that requires and preserves the published span extension before updating clients.
On 2026-10-28 Rafael confirmed that pre-decision evidence and exact call/session binding
are proven, closing `2my.4` and `3aam`; `2my.3` was already closed. This records owner-confirmed
qualification, not a new runtime run performed during documentation maintenance. Preserve the
following acceptance criteria for subsequent releases:

- Concurrent activities and equal span IDs across different traces resolve without mixing evidence.
- The protocol activity pair survives every adapter and CF/CE hop.
- Full required evidence, held-request integrity and authorization lineage are available before execution.
- Missing, delayed, ambiguous or sampled evidence and unauthorized reads fail explicitly.
- Old endpoints, retries, cancellation and readiness obey the same bounded hold budget.
- Independent upstream counts and trace/span-bearing audit corroborate allow, block and degradation.

## Direct item input target

Historical anchor: the September `direct-item-v1` proposal is superseded by ADR 0036.
Content-bearing requests, item/digest echoes, content-limit discovery and its retry cache are withdrawn.

### Reserved room for modify and inject

The enum labels already exist. Initial builds reject these actions explicitly; adding their future
semantics requires a separate decision and compatibility review (`-2my.8`). Allocation of future
fields is not a prerequisite to coding allow/block against the published API.

### The extra envelope

[ADR 0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md) owns the allocation
policy. Registry changes are reviewed PRs in this repository. A producer must send only allocated
keys; a CE must ignore keys it does not recognize. A local client test cannot prove that remote CE
implementations follow that rule. Values carry addressing/provenance, never content or nested JSON.

#### The key registry

| Key | Owner | Meaning | Value grammar | Status |
|---|---|---|---|---|
| `ioc.transport` | Enforcement Proxy | Which transport the mediated item arrived on. **Required on every submit, from every flavor** — a discriminator sent only when it is `slim` does not discriminate, because a CE cannot then tell HTTP from a SLIM adapter that forgot it | `http` \| `slim` | Allocated — 0031 |
| `ioc.enforcement.phase` | Enforcement Proxy | Authorize the response using SDK request references as a causal anchor | `a2a_response`; HTTP `l9_message` only, session/event/message required | Allocated — 0051; absent on requests |
| `ioc.item.kind` | Enforcement Proxy | Whether the item is an agent-to-agent message or a tool call — the distinction the HTTP-shaped payload cannot express | `l9_message` \| `tool_call` | Allocated — 0031 |
| `ioc.slim.source` | Enforcement Proxy | Source SLIM name triple | `<org>/<namespace>/<app>` | Allocated — 0031; present when `ioc.transport=slim` |
| `ioc.slim.destination` | Enforcement Proxy | Destination SLIM name triple **as addressed by the caller** — the governed name, not the AgentBridge's own. A CE reasoning about reach needs to know who the caller meant to talk to, not that the relay answered | `<org>/<namespace>/<app>` | Allocated — 0031; present when `ioc.transport=slim` |
| `ioc.slim.session_id` | Enforcement Proxy | Identity of a terminated caller-side SLIM session in the historical relay profile | opaque string | Allocated — 0031; required for legacy SLIM submissions, omitted by `shadi_verifier` |
| `ioc.adapter` | IoC Enforcement Proxy | Hosted adapter profile | `shadi_verifier` \| `openshell_middleware` | SHADi requires `ioc.transport=slim` and SLIM source/destination, but omits `ioc.slim.session_id` (ADR 0041). OpenShell requires `ioc.transport=http` and authenticated sandbox mapping. Other SLIM profiles retain legacy session validation |
| `ioc.slim.channel` | Enforcement Proxy | Group channel name, for group traffic | `<org>/<namespace>/<channel>` | Allocated — 0031; not populated by the current point-to-point A2A sender profile; group traffic is deferred (`-02j.2`) |
| `ioc.l9.episode_urn` | Enforcement Proxy | The L9 `message.episode` URN, the correlation key an episode-reasoning CE needs | L9 episode URN | Allocated — 0031; present where the payload is L9 |
| `ioc.observe.message_id` | Enforcement Proxy | Observe SDK message ID that pairs a protocol send with its receive (A2A `messageId`, MCP JSON-RPC `id`) | opaque string, 1–256 bytes, no control characters | Allocated — 0042; optional, any transport, A2A/MCP routes only |
| `ioc.observe.fork_id` | Enforcement Proxy | Observe SDK fork ID that groups fan-out activity | opaque string, 1–256 bytes, no control characters | Allocated — 0042; optional, any transport, A2A/MCP routes only |
| `ioc.observe.session_id` | Enforcement Proxy | Observe SDK session the activity belongs to; a pointer a CE can use to locate the SCOPE session, sender-asserted and never evidence on its own | opaque string, 1–256 bytes, no control characters | Allocated — 0042 (amended 2026-10-14); optional, any transport, A2A and MCP `tools/call` only |
| `ioc.observe.event_id` | Enforcement Proxy | Observe SDK `event.id` the sender carries for the activity (A2A `metadata.observe["event.id"]`, MCP `params._meta["event.id"]`); the `*.message.sent` event of the send (Observe SDK 1.0.56/1.0.57), which is the parent of the pre-call `tool.started` on the traceparent span; a CE pairs it with the span (`GET /api/v1/realtime/spans/{span_id}/events?event_types=tool.started`, the event whose parent is this ID) because `GET /api/v1/realtime/events/{event_id}` alone returns no input; with Observe SDK 1.0.58 that read returns the content (0042, amendment 2026-10-21). Sender-asserted and never evidence on its own | opaque string, 1–256 bytes, no control characters | Allocated — 0042 (amended 2026-10-20); optional, any transport, A2A and MCP only |

**Requirement versus implementation:** `pkg/cfenforcement` rejects unregistered keys, missing or
invalid transport, invalid item kinds, malformed SLIM names/session IDs and invalid episode URNs
before the RPC. SLIM submissions require source and destination; only the registered
`shadi_verifier` profile omits a session ID. Other SLIM submissions retain strict
legacy session validation. The `openshell_middleware` profile is accepted only with HTTP transport;
it does not permit SLIM addressing metadata. The
shared mediation core preserves `Extra`. The unused earlier enforcement wrapper has been removed.
Envoy route `item_kind` accepts only `l9_message`
or `tool_call`; the shared core derives `ioc.item.kind` from that canonical value. Existing
`item_kind: http` configurations must be migrated explicitly; transport is not an item kind.
SLIM's protocol-specific audit labels retain an explicit adapter mapping to the registry.

Grammar validation does not authenticate a peer. The SHADi authorization API binds a
verified host certificate URI SAN to operator-owned MAS/source/route IDs and peer DIDs.
The trusted hosts retain destination, sender signature and membership verification;
there is no external receiver authorization gate.
Envoy resolves configured IDs by direction/path, then requires the downstream certificate to be
presented, validated by Envoy, and contain the route's exact `source_uri_san`. Its resolved cluster
must equal `upstream_cluster`. These checks run before CF and again before forwarding an allow.
HTTP headers (including forwarded certificate headers) cannot supply this evidence. The operator
owns the mapping from URI SAN/cluster to CF IDs and the cluster's endpoint/TLS configuration.
In the automatic Docker profile, the controller generates that mapping from declared IDs and
supported Compose connections. The filter still consumes an explicit immutable route table.
The Go filter must immediately precede the router; later route mutation is unsupported.
The accepted [Istio outbound source mode](#istio-local-outbound-identity) is a separate
explicit exception: `istio_local_workload` authenticates a protected local Pod
binding rather than a downstream certificate. It requires an exact configured
namespace/Deployment UID/ServiceAccount/MAS/source, current Pod UID and hash,
individual approved IPs and native physical connection origin. It is outbound
only and mutually exclusive with certificate and insecure modes. Deployment
admission, CNI, security configuration and upstream TLS/SAN qualification are
administrator prerequisites; the Go filter does not independently verify network
policy. Missing or mismatched local evidence rejects before CF and forwarding.
For this protected outbound mode, a path may repeat for distinct exact upstream
clusters. Metadata selection uses the cluster resolved by native Envoy state;
request headers do not select the mapping. A governed path with an unexpected
cluster remains mediated and is rejected before CF rather than bypassing the
filter. Duplicate path/cluster pairs are invalid; certificate-bound and insecure
route tables retain unique paths.
`allow_insecure_local: true` explicitly disables source authentication for local fixtures only;
it still checks the cluster and is mutually exclusive with `source_uri_san`. Missing binding
configuration fails startup. See [deployment configuration](../../deployments/README.md#http-peer-binding)
and [SHADi identity limits](shadi-verifier.md#limits-and-verification).

Local metadata validation errors never invoke failure posture: both `fail_closed` and `fail_open`
reject them without an upstream call. Evidence is `degraded`, `local_validation`, with no invented
CF disposition. An identity mismatch before CF follows the same rule. A binding change detected
after CF preserves the returned disposition but records that it was not forwarded.

### Envoy sidecar generation gate

The Docker renderer sets three optional Go-plugin fields together: `activation_file`,
`activation_epoch` and `activation_generation`. The file path must be absolute. Existing plugin
configurations with all three fields absent retain their current behavior; a partial configuration
fails parsing. These fields configure the local adapter and add nothing to the CF request.

The controller publishes the read-only control file with `epoch`, `generation`, positive `revision`,
`revoked` and `expires_at` fields. The Go filter checks the file before mediation and checks again
before releasing an allowed request to the router. The gate rejects missing, malformed or oversized
state, a mismatched epoch/generation, revocation and expiry. It also rejects revision rollback and
changes to an observed revision. Rereading identical state cannot extend its observed monotonic
deadline: the timestamp and a maximum 30-second local lease both bound validity.

A gate failure returns a local rejection under either CF failure posture. If CF already returned
ALLOW, the final record retains that disposition and the decision-time MAS/source/destination IDs,
with `degraded`, `local_validation` and `not_called`. Requests already released retain their actual
transport outcome. The gate performs bounded local-file reads without a network service or polling
goroutine; the [setup contract](adapter-setup.md) owns controller renewal and retirement behavior.

The [gate tests](../../backend/internal/runtimegate/tests/file_test.go) and
[filter tests](../../backend/internal/adapters/envoy/tests/authorization/authorization_test.go) cover local expiry/revocation,
revision and clock rollback, and a held ALLOW rejected before `Continue`. On 2026-10-30, the rebuilt
Go filter loaded in actual Envoy. On 2026-11-02, the public Docker drivers passed ten lifecycle
cases per adapter and seven MCP/two-MAS cases per adapter, with real forwarding effects and
received/stored canonical IDs. These runs use an explicit published-contract CF test double;
they do not establish production CF/CE policy acceptance. See the named
[architecture evidence](../architecture.md#deployment-environments-constraints-and-degradation-modes)
and the separate native Kubernetes qualification boundary.

## Connection and decision deadline

The retrying CF client uses one per-mediation timeout for waiting on a connection, dialing and
calling `GetDisposition`. It defaults to 2s and respects earlier caller deadlines. Completing a
dial does not restart the RPC budget. Concurrent callers share one connection attempt; canceling
one caller releases that caller without canceling the others' attempt. The shared dial has its
own configured timeout, so it remains bounded even if all callers leave. A later mediation can
retry a failed connection attempt. Closing the client cancels the dial, disposes of any late
connection and prevents reopening. Cancellation and deadline expiry retain their distinct gRPC
status codes; other connection failures are `Unavailable`. Metadata validation still precedes
connection acquisition and cannot be bypassed through failure posture.

The timeout is configured through `CF_ENFORCEMENT_TIMEOUT`. On 2026-10-28 Rafael confirmed
that the setting and NOA latency measurements resolve `2my.6`. This records owner-accepted
completion; it does not introduce a numeric production percentile/SLO or a new test run.

## Still open after 0011 — read as a gap list against the published v1

On 2026-10-28 Rafael confirmed that workspace no longer applies; `2ex` is closed and no
`workspace_id` extension is requested. `mas_id` remains in the published contract. Pre-decision
evidence and exact call/session binding (`2my.4`, `3aam`) are also closed as confirmed above.

| Topic | Owner/dependency | Effect |
|---|---|---|
| Reasons and deciding-CE identity | CF response extension; Jean decided on 2026-10-29 to request it as a compatible, non-blocking v1 extension (`2my.1`) | Not a December prerequisite. Audit retains optional fields but cannot invent values |
| Release compatibility / activity-reference support | CF; `-hck.1` | Required-route rollout must verify provider support against the published contract |

## Where it lives

[CF client](../../backend/pkg/cfenforcement/client.go),
[registry](../../backend/pkg/cfenforcement/registry.go),
[mediation core](../../backend/internal/core/mediation/service.go).
[Enforcement rules](enforcement-rules.md) own apply semantics; [request log](request-log.md) owns
local evidence; [tracing contract](tracing-contract.md) is deferred architecture.


## Related CFN audit persistence agreement

Published `GetDisposition` returns a decision; it is not audit ingestion or a persistence receipt.
The CFN-owned append contract uses its pinned generated client directly from each adapter, through
one bounded volatile queue and the same CF transport/connection as disposition calls.
[ADR 0047](../decisions/0047-cfn-only-audit-without-proxy-persistence.md) and the
[persistence specification](audit-persistence-settings.md#cfn-grpc--implementation-note) own
committed acknowledgements, record-ID retry semantics and CFN storage ownership. The proxy has no
local audit database, journal listener, query/settings API or owned audit protobuf.
The additive OpenShell middleware variants from CFN PR #78 are adopted with conversion/validation
tests. Named native OpenShell campaigns also verified committed CFN readback and independent
receiver effects; see the [audit evidence](audit-persistence-settings.md#openshell-compatibility).
The converter preserves authorization and linked response variants; invalid records fail
validation with no local fallback. `hck.2` retains release qualification. Production transport/profile
qualification remains separate; earlier journal-based campaigns are historical evidence for their
recorded revisions, not runtime proof of the direct path. No CFN schema or storage model is duplicated.
This work is distinct from the deferred `ioc.cf.tracing.v1` contract.

## Istio local outbound identity

Accepted by Rafael on 2026-10-28 through the dated ADR 0037 amendment. The
explicit `istio_local_workload` mode binds one namespace/Deployment UID/
ServiceAccount/MAS/source to the trusted Pod boundary. It does not authenticate
individual processes in that Pod or protect against compromise of its application.
Inbound retains validated downstream certificate and exact URI SAN checks.

The Go adapter reads kubelet-projected Pod UID, namespace and configuration hash
and an operator-owned read-only binding with individually approved Pod UIDs/IPs.
A native Lua accessor supplies physical connection origin through dynamic
metadata, never request identity headers. The adapter requires that origin to
be loopback or an approved local Pod IP, with exact workload/cluster matching
before CF and again before forwarding. Missing, foreign, stale or revoked
bindings fail closed regardless of CF posture. Replacements inherit no approval.

Protected canonical inputs bind the supplied IDs to exact workload owners. The controller
qualifies actual Pod ServiceAccounts, owner chains, IPs, configuration hashes, privileges,
trusted artifacts/mounts, filter composition and selected endpoint ports before publishing
per-Pod grants. Istio CNI and the ABI-qualified integration remain installation requirements;
Pods using an unqualified redirect path cannot activate this source mode.
The qualified native Istio/CNI profile uses proxy UID/GID `1337`. Each application
must declare its effective UID and primary GID in the container or inherited Pod security context;
unknown image defaults and either excluded ID cannot qualify. An overridden proxy identity cannot
redefine the qualified kernel exclusions. Supplementary/FSGroup membership alone does not change
the socket's primary GID and is not rejected. Unsupported traffic-exclusion or interception
overrides also prevent qualification. Revoking a proxy grant does not block raw traffic that an
unsafe configuration excludes from the kernel redirect; such a workload is outside this profile,
not a successfully protected application.
The qualified mesh supplies the `istio-proxy` container at Pod injection time. Owner-defined
containers or initializers with that reserved name are unsupported and rejected before template
staging and during admission qualification; retaining the correct image does not authorize custom
execution hooks in the trusted proxy role.

Changes revoke affected admissions before staging replacements and automatically qualifying
current Pods. Runtime readers use the protected API grant with a maximum 30-second lease;
projected-volume refresh cannot renew it. Held authorizations retain their original expiry
and become invalid after observed revocation. There is no administrator approval or manual
profile deployment path. See [configuration updates](../../deployments/helm/ioc-enforcement-proxy/operator.md#configuration-updates).

Implementation evidence (2026-10-28): build and Go tests passed; Python suite
371 tests with three opt-in skips; standalone Envoy TLS/route regression passed.
The current Linux plugin passed eleven origin/carrier cases on pinned Istio
`proxyv2@sha256:33d4df3e5ada35be28e86fd84212cab895cd506405f3f5eb3dd4c0a33d90c881`,
with five CF requests, five independent upstream calls and eleven final records.
Artifacts and plugin/Wasm hashes are in
`integration-results/istio-identity/native-istio-final/`. Those Docker results alone did not qualify Kubernetes. The subsequent integrated
run below supplies the bounded Pod/CNI and mesh identity evidence.

### Integrated Kubernetes identity qualification — 2026-10-29

The isolated `ioc-identity-01a18327` Minikube profile ran Kubernetes 1.35.1,
Calico and Istio CNI/istiod 1.30.2 with the pinned proxy image recorded above.
The chart's operator adopted real Deployments; actual admitted Pod ownership,
ServiceAccount, configuration hash, individual UID/IP approvals, application
capabilities and proxy-only mounts were checked. The source ServiceAccount had
no permission to mutate Deployments, catalogue/configuration, EnvoyFilters or
bindings, create Pods or read Secrets.

Inbound accepted the expected mesh certificate and rejected a different trusted
ServiceAccount despite spoofed headers; plaintext without a client certificate
was reset. Local outbound denied before individual approval and allowed after it.
A new replica with the same ServiceAccount inherited no grant; explicit approval
activated it and revocation denied again after projected-volume propagation
(measured 14 seconds in this run, not a revocation SLO). Calico NetworkPolicy
blocked remote access to the outbound listener, including from a same-SA Pod.
Each final negative identity/destination control produced zero additional CF and
independent backend calls. Exact cluster mismatches denied locally. A wrong-SAN
backend failed TLS; changing only the expected SAN for that same endpoint allowed
it, after which the original selector and TLS policy were restored.

The run exercised eleven routed carrier cases across both directions and two
missing-carrier cases at zero sampling. Six additional raw mTLS inbound cases
avoided sender-side normalization: absent/valid sampled/valid unsampled carriers
allowed, malformed/empty/duplicate carriers denied. The raw client used a
short-lived test certificate issued with Rafael's explicit authorization from
this disposable mesh CA; private material existed only in private temporary
locations and was deleted. Each case produced one final record, and the six raw
requests produced exactly three CF calls. CF references, independent backend
responses and exported HCM parent/child linkage were checked; no bridge headers
reached the application. Both workload bindings reached `Qualified=True`.

Two runtime defects were corrected with tests in existing files: API-defaulted
DownwardAPI `defaultMode: 0644` had caused false ownership conflicts, and resumed
TLS sessions made Envoy report `PeerCertificateValidated=false` despite retaining
the SAN. The operator now disables both stateful and stateless resumption on
selected inbound TLS chains, and its probe verifies the active settings. Full
certificate/SAN validation remains required. Eight consecutive sampled inbound
connections passed after confirming the loaded policy.

Evidence is under `integration-results/istio-identity/kubernetes/`, especially
`qualification-summary.json`, `complete-evidence.json`, active proxy dumps,
`qualified-negative-counts.json`, `raw-mtls-inbound-carriers.json`, approval
lifecycle and admitted-Pod/RBAC snapshots. Earlier failed attempts remain there.
The MAS CRD surface was test-owned; the operator/Go/Wasm were current local
artifacts. A fixture image needed an explicit operator command override; this
was not a published-image packaging qualification. CF and the acknowledged
plaintext journal were contract fixtures. This closes the scoped `9xf.2.2`
identity/transport gate, not real CF/production-CE compatibility, secure journal
lifecycle (`9xf.2.1`), production CFN audit delivery or universal bypass resistance.

The subsequent [protected NOA and secure-journal qualification](../../demos/mini-kube/noa/docs/validation.md),
integrated through PR #361 on 2026-10-29, completes the bounded `9xf.2.1` and
`goak.23` follow-up with real CFN/Demo CE/OXP, strict mesh identity, credential
rotation and journal outage/recovery evidence. This is separate from the fixture
run above and does not establish production acceptance or CFN audit delivery.
