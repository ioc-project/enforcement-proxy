# Spec — Enforcement contract

Current wire authority: CF-owned `api/proto/enforcement/v1/enforcement.proto` in
`github.com/cisco-eti/ioc-scale-cfn-svc`, consumed at
`v0.0.0-20260821165918-6226f5cb3017` by [backend/go.mod](../../backend/go.mod).
We consume generated types rather than copying the CF proto into this repository.
This specification distinguishes the published wire contract, proxy requirements and proposals.

## The three tiers

| Tier | Reads context | Interacts with MAS | Applies enforcement |
|---|---|---|---|
| Analytics | Yes | No | No |
| Active | Yes | Yes, within its capability boundary | No |
| Enforcing | Yes | Yes | Through the in-path proxy |

## The Enforcing-tier exchange

Proxy → CF `GetDisposition` → CF-selected CEs → CF disposition → proxy application.
The proxy never calls or orchestrates CEs and has no Cognition Store/trajectory read path.

## What a CE is

A service reached and orchestrated by CF. CE transport and policy implementation are CF-side
concerns; the proxy holds only the CF client. A deterministic external CE is permitted for the
integration demo, with the limited claims in [ADR 0034](../decisions/0034-demo-profiles-and-permitted-claims.md).

## `ioc.cf.enforcement.v1` at a glance

Service `Enforcement` has one published RPC, `GetDisposition`; it has no `GetInfo` RPC.
The blocking call is reference-only under ADR 0011.

| Published request | Meaning |
|---|---|
| `payload.mas_id` | Configured MAS identity |
| `payload.source_agent_id` | Configured/resolved source identity |
| `payload.destination_agent_id` | Intended destination identity |
| `payload.trace_id` | Correlation; not an exact-item identifier |
| `extra` | Registered flat string metadata below; never message content |

The response carries `action` (`ALLOW`, `BLOCK`, `MODIFY`, `INJECT`) and a `modify` boolean.
The proxy implements allow/block only; modify/inject and unknown action values produce explicit
unsupported errors. The enum labels exist but there is no executable modify/inject content contract.
Do not infer replacement content or behavior from the boolean.

Not shipped: workspace identity, mediation-item identity, decision reason, deciding-CE identity,
or a content-bearing request/response. The commented `reserved 3` in the published response is
not an active protobuf reservation. Adding a fresh protobuf field can be binary-wire-compatible;
behavior, field-number allocation and rollout still require CF agreement. See
[protobuf evolution guidance](https://protobuf.dev/programming-guides/proto3/#updating).

## The agreed shape — settled 2026-08-12 with the CF team lead

The agreement is reference-only, proto-first, blocking submission (ADR 0011). The table above is
what actually shipped; agreed/proposed fields absent from that table are not wire requirements.
CF was expected to resolve previously ingested content. There is currently no proxy producer of
that content, so the current implementation establishes metadata-based decisions only.

### Item-level correlation

The proxy-side decision on 2026-09-18 selects a UUIDv7 `mediation_item_id`, minted once per logical
item and reused on decision retries. It must identify the same item in CF input and decision
response. CF agreement and implementation remain pending; see the target profile below.
The audit record's current UUID and a trace ID do not implement that contract.

### Ingestion ordering

A post-apply emit cannot satisfy a decision waiting for the same content. The earlier server-side
buffer-and-wait proposal was incomplete without a producer that starts before the wait.
[Proposed ADR 0033](../decisions/0033-content-availability-and-item-identity-before-enforcement.md)
records the alternatives. [Accepted ADR 0036](../decisions/0036-cfn-enforcement-contract-v1.md)
selects direct bounded content in `GetDisposition` on 2026-09-18. The published baseline remains
reference-only until CF implements and releases it.
Do not put bodies/tool arguments into `extra`.

## Direct item input target

**Accepted contract on 2026-09-18; not shipped.** This section is the consumer contract for PR #310
and Beads `2my.3`/`2my.4`. Field numbers below are the accepted additive target against the published
baseline; CF must implement them before generating and releasing its module.
The proxy continues consuming CF-generated types. No duplicate production proto is introduced.

### Proposed wire additions

```proto
// Existing extra=1 and payload=2 remain unchanged.
message GetDispositionRequest {
  map<string, string> extra = 1;
  GetDispositionPayload payload = 2;
  DecisionItem item = 3;
}

message DecisionItem {
  string mediation_item_id = 1; // canonical UUIDv7, minted by proxy
  bytes content = 2;           // complete decision input, never audit truncation
  string media_type = 3;       // application/json for initial profile
  bytes content_sha256 = 4;    // exactly 32 bytes; SHA-256 of content
  InteractionClass interaction_class = 5;
  ItemDirection direction = 6;
}

enum InteractionClass {
  INTERACTION_CLASS_UNSPECIFIED = 0;
  INTERACTION_CLASS_MCP_TOOL_CALL = 1;
  INTERACTION_CLASS_A2A_DELEGATION = 2;
  INTERACTION_CLASS_AGENT_RESPONSE = 3;
}
enum ItemDirection {
  ITEM_DIRECTION_UNSPECIFIED = 0;
  ITEM_DIRECTION_REQUEST = 1;
  ITEM_DIRECTION_RESPONSE = 2;
}

message GetDispositionResponse {
  Action action = 1; // existing nested Action enum and numbers unchanged
  bool modify = 2;
  reserved 3;
  DenialReason denial_reason = 4;
  string reason = 5;
  string deciding_component_identity = 6;
  string mediation_item_id = 7;
  bytes content_sha256 = 8;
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

message GetInfoRequest {}
message GetInfoResponse {
  uint32 contract_version = 1;
  repeated GetDispositionResponse.Action supported_actions = 2;
  repeated InteractionClass supported_action_classes = 3;
  repeated string supported_input_profiles = 4;
  uint32 max_content_bytes = 5;
  uint32 decision_retry_window_seconds = 6;
}
// Add GetInfo(GetInfoRequest) returns (GetInfoResponse) to Enforcement.
```

### Response

These are schema excerpts, not generated or compiled implementation. The profile identifier is
`direct-item-v1`, contract_version is `1`, and only allow/block are executable. Modify/inject
stay named but forbidden; `modify` must be false. Response field 3 is retired, not a future
content slot. GetInfo reports effective endpoint guarantees, including routing to a suitable
subset of CEs; it is neither an intersection nor a union of private CE metadata. Checks and
matcher strategies remain private to CF/CE. Every valid target disposition identifies its
deciding CE or CF aggregation component. Block requires a concrete denial reason; allow requires
an unspecified denial reason. Optional diagnostic text must not expose content or credentials.

### Capability discovery

The proposed GetInfo RPC has an empty request and the response shown above. Advertise
direct-item-v1 only when its full input, binding and retry guarantees are implemented, with
positive bounds. Capability discovery stays outside the per-item decision path. The rollout
section defines old-server handling; capability metadata cannot make an unsupported route safe.

### Identity, bytes and ordering

Mint the item ID once after holding the complete supported item and before the first decision
attempt. Distinct items in one trace get distinct IDs. Retries keep identical identity, destination,
class, direction, media type, bytes and digest. Record that ID in final audit evidence separately
from the audit-record UUID; trace ID remains conversation correlation.

For initial MCP tools/call, content is the complete validated UTF-8 JSON-RPC request, including
method, tool name and arguments. For A2A, serialize the complete decoded SendMessage request once
as UTF-8 JSON before the first attempt and retain those bytes across retries. The exact A2A JSON
mapping and schema version must be agreed with CF before advertising that class: Go SDK JSON
and protobuf JSON are not assumed equivalent. A shared fixture must cover complete message and
configuration fields. CF must not require
cross-language JSON reserialization to reproduce the hash. Envoy supports this profile only for
explicitly configured, complete JSON bodies with a declared supported interaction class and
direction; arbitrary HTTP bodies and opaque protocols are not implied. Responses require a
separately supported interception path and are not enabled merely by defining an enum value.

CF validates the digest and authenticates/authorizes the caller for the identity envelope before
CE evaluation. The digest detects content mismatch; it does not authenticate the sender. Bind the
item ID to the authenticated caller scope, MAS, source/destination, trace, class, direction, media
type, bytes and registered metadata. Do not resolve the held item through trace_id or replace it
with the latest ingested item. Surrounding trajectory context may still be resolved server-side.
CF must make this exact content available to every selected CE before deciding; CE integrations
that cannot consume it cannot advertise the corresponding class.

The response echoes the item ID and digest. The proxy validates both before applying the action.
An allow with a missing/wrong ID or digest is rejected, including under fail-open. No separate
ingestion operation, tracing emitter or post-apply audit event supplies the held item to CF.

### Bounds, retries and privacy

Proposed initial hard maximum: **1 MiB (1,048,576 bytes)** of content per item. CF advertises a
positive maximum no larger than that ceiling; deployments may choose smaller limits. The proxy
applies the minimum of its configured bound and CF's advertised bound before making the RPC.
The initial media type is application/json with valid UTF-8; no compressed content is accepted.
Missing/empty, malformed or truncated content is invalid. Never truncate or substitute redacted
audit capture as policy input. Oversize and unsupported input reject before upstream execution.

The retry window is **300 seconds from CF's first accepted receipt**, advertised by CF and subject
to CF acceptance. A request must have a deadline; CF bounds evaluation by the earlier of that
deadline and the end of this window. Expiry cancels evaluation; retain the in-flight coordination
record until its workers have stopped, so expiry cannot start a concurrent evaluation. The proxy
bounds retries by its original deadline and 300 seconds from its first send, whichever is earlier.
Within that
window, CF coalesces concurrent identical decision attempts and returns the same completed result;
different inputs under the same scoped ID return ALREADY_EXISTS. Terminal dispositions are cached;
transient failures may be retried with the same input while the original deadline remains valid.
Across CF replicas, affinity or shared state must uphold this guarantee; a process-local cache
alone is insufficient. Proxy retries do not restart the decision deadline or repeat execution.
After the window, the proxy must not resubmit the item or treat it as a new item to obtain a new
decision. This is decision retry handling, not an exactly-once upstream execution guarantee.

Use authenticated encrypted RPC outside explicit local fixtures. Raw decision input is available
only for the in-flight CF/CE evaluation; release it when evaluation ends. Do not log it, attach it
to status messages, or persist it as tracing by default. Retry records retain only the scoped ID,
identity binding/digests, terminal result and expiry; delete them after the retry window. Any CE
retention beyond evaluation requires an explicit documented agreement. Audit capture keeps its
separate bounds/redaction/access policy and may differ from decision input.

### Deadline and error handling

One caller deadline covers connection wait, transfer, CF context/CE work and response validation.
CF propagates the remaining deadline and cancellation to its dependencies. No server-side wait
for a post-decision emit is permitted. The current 2s default is still development configuration;
CF/CE latency measurements and the production SLO remain `2my.6`/`bpj`.

| Condition | Target result | Proxy behavior |
|---|---|---|
| CE policy denial | ACTION_BLOCK + reason + decision source + item binding | Explicit denial, no forwarding |
| Malformed/missing content, digest or identity | INVALID_ARGUMENT | Reject without failure-posture fallback |
| Content exceeds limit | RESOURCE_EXHAUSTED (input bound) | Reject without forwarding |
| Same scoped ID, different bound input | ALREADY_EXISTS | Reject without forwarding |
| Unauthorized identity or missing authentication | PERMISSION_DENIED / UNAUTHENTICATED | Reject without forwarding |
| Missing input profile or unsupported class | FAILED_PRECONDITION | Reject; no legacy fallback |
| MAS unknown | NOT_FOUND | Reject; identity/configuration error |
| CF/required CE unavailable or deadline expired | UNAVAILABLE / DEADLINE_EXCEEDED | Configured failure posture; record degradation |
| Canceled caller | CANCELLED | Stop; no new forwarding |
| Invalid response binding or CF/CE contract violation | Local validation / INTERNAL | Reject; never reinterpret as CE block |

Fail-closed remains the default. An explicitly configured fail-open deployment may forward on
availability/timeout failure without a validated CF disposition and must audit that degradation.
It does not bypass input, identity or response-binding validation. CF must not use the input-bound
RESOURCE_EXHAUSTED category for overload; overload is UNAVAILABLE in this profile.

### Rollout and evidence required to close the agreement

CF implements the accepted field allocation, input mapping, limits, retention, retry guarantees and
error categories, then publishes the additive proto, regenerated clients and endpoint behavior. The
proxy then updates its pinned dependency and adapters. Existing binary field numbers remain
unchanged. New servers may explicitly support legacy metadata-only routes separately. A new
content-required route checks GetInfo for direct-item-v1, its class and bounds before use; an old
server returning UNIMPLEMENTED must not silently evaluate it as metadata-only. Capability loss or
rolling-version mismatch fails closed for that route. No content goes into extra.

Acceptance must exercise the actual proxy and CF/CE implementation:

- Two concurrent items sharing trace/source/destination but different IDs/content receive and
  apply the decisions for their own content; a CE reads the supplied bytes.
- An identical retry, including across CF replicas, does not trigger a second policy evaluation
  once the first terminal result is available; conflicting reuse is rejected.
- Wrong echoed ID/digest, oversize/invalid input and unsupported capability never forward under
  either failure posture. An old server cannot silently accept a content-required route.
- Cancellation and deadline propagation are bounded; unavailable CF uses the configured posture.
- Independent upstream counts show allowed execution and zero execution for rejected/blocked
  items; final journal records preserve the mediation ID, actual outcome and loss limitations.

`2my.3` and `2my.4` remain open until CF implementation and wire-visible behavior are recorded.
Acceptance of this contract is not proof that the provider has adopted it.

### Reserved room for modify and inject

The enum labels already exist. Initial builds reject these actions explicitly; adding their future
semantics requires a separate decision and compatibility review (`-2my.8`). Allocation of future
fields and a capability RPC are not prerequisites to coding allow/block against the published API.

### The extra envelope

[ADR 0031](../decisions/0031-slim-addressing-travels-as-registered-extra-keys.md) owns the allocation
policy. Registry changes are reviewed PRs in this repository. A producer must send only allocated
keys; a CE must ignore keys it does not recognize. A local client test cannot prove that remote CE
implementations follow that rule. Values carry addressing/provenance, never content or nested JSON.

#### The key registry

| Key | Owner | Meaning | Value grammar | Status |
|---|---|---|---|---|
| `ioc.transport` | Enforcement Proxy | Which transport the mediated item arrived on. **Required on every submit, from every flavor** — a discriminator sent only when it is `slim` does not discriminate, because a CE cannot then tell HTTP from a SLIM adapter that forgot it | `http` \| `slim` | Allocated — 0031 |
| `ioc.adapter` | Enforcement Proxy | Explicit hosted-hook metadata profile | `shadi_hooks` | Allocated - 0038; requires SLIM |
| `ioc.shadi.point` | Enforcement Proxy | Authorization gate, not an execution or response observation | `sender` \| `receiver` | Allocated - 0038; required for hosted hooks |
| `ioc.item.kind` | Enforcement Proxy | Whether the item is an agent-to-agent message or a tool call — the distinction the HTTP-shaped payload cannot express | `l9_message` \| `tool_call` | Allocated — 0031 |
| `ioc.slim.source` | Enforcement Proxy | Source SLIM name triple | `<org>/<namespace>/<app>` | Allocated — 0031; present when `ioc.transport=slim` |
| `ioc.slim.destination` | Enforcement Proxy | Destination SLIM name triple **as addressed by the caller** — the governed name, not the AgentBridge's own. A CE reasoning about reach needs to know who the caller meant to talk to, not that the relay answered | `<org>/<namespace>/<app>` | Allocated — 0031; present when `ioc.transport=slim` |
| `ioc.slim.session_id` | Enforcement Proxy | Identity of the terminated caller-side SLIM session | opaque string | Required for relay SLIM records; optional only for the hosted-hook profile (0038) |
| `ioc.slim.channel` | Enforcement Proxy | Group channel name, for group traffic | `<org>/<namespace>/<channel>` | Allocated — 0031; **not populated in December** — the bar is point-to-point A2A/SLIMRPC and native MCP/SLIM; group traffic is deferred (`-02j.2`) |
| `ioc.l9.episode_urn` | Enforcement Proxy | The L9 `message.episode` URN, the correlation key an episode-reasoning CE needs | L9 episode URN | Allocated — 0031; present where the payload is L9 |

**Requirement versus implementation:** `pkg/cfenforcement` rejects unregistered keys, missing or
invalid transport, invalid item kinds, malformed SLIM names/session IDs and invalid episode URNs
before the RPC. Relay SLIM submissions require source, destination and session ID.
The explicit `ioc.adapter=shadi_hooks` profile requires source, destination and hook point,
but session ID is optional because the pinned hook API does not expose it. Never invent one.
Hosted names are operator-configured logical labels mapped to certificate/DID identities;
they do not claim to expose the actual transient transport name/session. The
shared mediation core preserves `Extra`. The unused earlier enforcement wrapper has been removed.
Envoy route `item_kind` accepts only `l9_message`
or `tool_call`; the shared core derives `ioc.item.kind` from that canonical value. Existing
`item_kind: http` configurations must be migrated explicitly; transport is not an item kind.
SLIM's protocol-specific audit labels retain an explicit adapter mapping to the registry.

Grammar validation does not authenticate a peer. AgentBridge uses operator-owned route/CF IDs;
native ingress checks the source name and authenticated identity, and MCP checks response sources
against the configured destination. A2A local non-MLS compatibility skips native source checks.
Envoy resolves configured IDs by direction/path, then requires the downstream certificate to be
presented, validated by Envoy, and contain the route's exact `source_uri_san`. Its resolved cluster
must equal `upstream_cluster`. These checks run before CF and again before forwarding an allow.
HTTP headers (including forwarded certificate headers) cannot supply this evidence. The operator
owns the mapping from URI SAN/cluster to CF IDs and the cluster's endpoint/TLS configuration.
The Go filter must immediately precede the router; later route mutation is unsupported.
`allow_insecure_local: true` explicitly disables source authentication for local fixtures only;
it still checks the cluster and is mutually exclusive with `source_uri_san`. Missing binding
configuration fails startup. See [deployment configuration](../../deployments/README.md#http-peer-binding)
and [SLIM identity limits](mcp-mediation.md#limits-and-identity).

Local metadata validation errors never invoke failure posture: both `fail_closed` and `fail_open`
reject them without an upstream call. Evidence is `degraded`, `local_validation`, with no invented
CF disposition. An identity mismatch before CF follows the same rule. A binding change detected
after CF preserves the returned disposition but records that it was not forwarded.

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

This timeout bounds the client operation; it is a development setting, not a production SLO or
an agreement about CF/CE latency.

## Still open after 0011 — read as a gap list against the published v1

| Topic | Owner/dependency | Effect |
|---|---|---|
| Exact content and item identity | Jean/Rafael with CF; `-2my.3`, `-2my.4` | Gates content-aware enforcement |
| Workspace/MAS identity semantics | Portfolio and CF; `-2ex` | Requires agreement before multi-tenant claims |
| Decision deadline | CF aggregate latency; `-2my.6`, `-bpj` | Current 2s is a development default, not an SLO |
| Reasons and deciding-CE identity | CF response extension | Audit retains optional fields but cannot invent values |
| Capabilities / future content fields | CF; `-4t7`, `-2my.5`, `-2my.8` | Follow-up evolution, not a blanket adapter blocker |

## Where it lives

[CF client](../../backend/pkg/cfenforcement/client.go),
[registry](../../backend/pkg/cfenforcement/registry.go),
[mediation core](../../backend/internal/core/mediation/service.go).
[Enforcement rules](enforcement-rules.md) own apply semantics; [request log](request-log.md) owns
local evidence; [tracing contract](tracing-contract.md) is deferred architecture.
