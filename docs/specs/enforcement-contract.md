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

`-2my.3` proposes a UUIDv7 `mediation_item_id`, minted once per logical item and reused on decision
retries. It must identify the same item in CF input and decision response. It is pending CF agreement.
The audit record's current UUID and a trace ID do not implement that contract.

### Ingestion ordering

A post-apply emit cannot satisfy a decision waiting for the same content. The earlier server-side
buffer-and-wait proposal was incomplete without a producer that starts before the wait.
[Proposed ADR 0033](../decisions/0033-content-availability-and-item-identity-before-enforcement.md)
prefers a bounded content-bearing submit, with pre-decision indexed ingestion as the reference-only
alternative. Neither is accepted or implemented. Do not put bodies/tool arguments into `extra`.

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
| `ioc.item.kind` | Enforcement Proxy | Whether the item is an agent-to-agent message or a tool call — the distinction the HTTP-shaped payload cannot express | `l9_message` \| `tool_call` | Allocated — 0031 |
| `ioc.slim.source` | Enforcement Proxy | Source SLIM name triple | `<org>/<namespace>/<app>` | Allocated — 0031; present when `ioc.transport=slim` |
| `ioc.slim.destination` | Enforcement Proxy | Destination SLIM name triple **as addressed by the caller** — the governed name, not the AgentBridge's own. A CE reasoning about reach needs to know who the caller meant to talk to, not that the relay answered | `<org>/<namespace>/<app>` | Allocated — 0031; present when `ioc.transport=slim` |
| `ioc.slim.session_id` | Enforcement Proxy | Identity of the terminated caller-side SLIM session | opaque string | Allocated — 0031; present when `ioc.transport=slim` |
| `ioc.slim.channel` | Enforcement Proxy | Group channel name, for group traffic | `<org>/<namespace>/<channel>` | Allocated — 0031; **not populated in December** — the bar is point-to-point A2A/SLIMRPC and native MCP/SLIM; group traffic is deferred (`-02j.2`) |
| `ioc.l9.episode_urn` | Enforcement Proxy | The L9 `message.episode` URN, the correlation key an episode-reasoning CE needs | L9 episode URN | Allocated — 0031; present where the payload is L9 |

**Requirement versus implementation:** `pkg/cfenforcement` rejects unregistered keys, missing or
invalid transport, invalid item kinds, malformed SLIM names/session IDs and invalid episode URNs
before the RPC. SLIM submissions require source, destination and session ID. The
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
