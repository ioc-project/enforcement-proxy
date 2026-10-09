# NOA Envoy Full Request Coverage

Status: implementation in progress, 2026-10-09; explicitly authorized by Rafael.
The local Compose routes and clients are implemented. A live moderator prompt
used all three specialists through Envoy with nested MCP and LLM decisions.
The six explicit call lifecycle events were confirmed in ClickHouse after a live
schedule delegation. The expanded allow/block/outage matrix and SHADi regression
remain pending; no completed qualification or merge-readiness claim is made.

## Intent and Boundary

The Docker Compose NOA demo must demonstrate real MAS activity protected by Envoy,
not merely a single schedule delegation. Preserve the upstream moderator,
schedule, itinerary and concierge agents, their tools and fictional data. Keep
`make demo name=noa adapter=envoy infra=docker` and explicit container names.
SHADi retains its current schedule A2A coverage; do not claim MCP/LLM support there.
Change only this repository's overlay, reusable demo adapters and required proxy
tests/configuration. Do not modify or publish `oxp-sample-apps`, CF or OXP.

## Coverage Matrix

| Source | Destination | Governed request |
|---|---|---|
| moderator | schedule_agent | A2A delegation |
| moderator | itinerary_agent | A2A delegation |
| moderator | concierge_agent | A2A delegation |
| schedule_agent | MCP server | Document discovery and schedule/document reads |
| itinerary_agent | MCP server | Graph queries and calculations |
| concierge_agent | MCP server | Document discovery, fare reads and calculations |
| moderator and all three specialists | LLM gateway | Every model request, including tool-selection rounds |

MCP initialize, discovery, notifications and session lifecycle must also traverse
the configured gateway, with explicit control-plane handling rather than being
mislabeled as tool execution. Govern each `tools/call` before its execution.
Reject unsupported batch/framing or request methods explicitly rather than
silently forwarding them. Test actual Streamable HTTP session behavior.

This covers supported outbound requests before invocation. Response transport
and audit completion are retained; response-content authorization, arbitrary
HTTPS interception, production containment and universal protocol support are
not claimed. LLM retries create separately mediated requests.

## Recommended Design

Extend the existing private Go socket/HTTP A2A bridges for all three specialist
destinations. In Envoy mode, remove their ordinary direct SLIM dispatch path and
register private execution endpoints for each specialist. Continue using the
existing agents; do not duplicate their business logic or invent all-pairs A2A.

Add agent-scoped HTTP egress integration for the existing MCP and OpenAI-compatible
clients. Requests cross explicit Envoy routes bound to operator-configured
source identities and upstream clusters, not caller-supplied identity headers.
Reuse shared Go demo adapters where applicable instead of adding a parallel
Python proxy service. Agent-specific client construction stays in the overlay;
the application process and adapters remain trusted demo components.

Only the designated gateway reaches the external LLM endpoint. Validate upstream
TLS and hostname, preserve the provider API contract and keep credentials out of
activity bodies, audit captures and logs. Do not implement generic CONNECT/MITM.
Set bounded body/time limits; reject oversized or unsupported requests before
upstream execution. Preserve streamed MCP/LLM response behavior where supported;
do not buffer an unbounded SSE response or claim token-by-token enforcement.

For each governed request, trusted demo instrumentation publishes the exact held
activity body into OXP before dispatch. Bind that activity reference to the
request passed through Envoy. CF remains reference-only; the CE resolves content.
Use the existing white-box publication model and registered CF metadata; do not
add a backend OXP read path or change the published CF protobuf.

If publication, OXP visibility, identity validation, CF or Envoy fails, do not
call the upstream. Never fall back to local tools, direct SLIM, direct MCP or the
external LLM endpoint. Use separate Compose network reachability for applications,
MCP/executors and external egress. Qualification must demonstrate prohibited
direct paths fail; a trusted combined runtime is not independent per-agent isolation.
Infrastructure traffic to OXP/OTLP and health checks is explicitly distinguished
from governed agent requests, not classified as MCP or LLM activity.

An endpoint-only rerouting approach was considered but is insufficient: it does
not establish per-agent identity, per-call evidence or absence of fallback. A
generic transparent TLS interceptor was rejected as outside the current adapter.

## Decisions and Evidence

Reuse Envoy's Go mediation core and final transport records. Audit each governed
request with source, destination, protocol, activity reference, decision and
upstream invocation evidence. Observe nested LLM/MCP calls within specialist
execution without confusing them with the parent A2A call or mixing their IDs.

Demo denial rules remain deterministic fixtures, not semantic security engines.
Keep policy ownership in CF/CE; a client-side prompt match is not an enforcement
decision. Requests blocked at a dependency may make the moderator return a
refusal; verify the protected invocation counter rather than only API HTTP status.

## Acceptance

- Regression tests exercise each real agent/client path and protocol framing.
- Each A2A route and each specialist's MCP tool family has allow/block evidence,
  exact OXP activity correlation and independent execution counts.
- Moderator and specialist LLM requests have allow/block and independently
  observed gateway invocation counts; denied calls never reach the provider.
- Isolated OXP, CF and Envoy outages fail closed for A2A, MCP and LLM paths.
- A live prompt uses all three specialists, MCP tools and the configured LLM,
  and Explorer contains their correlated decisions, without claiming all-pairs A2A.
- SHADi qualification continues to pass with its previous, narrower scope.
- Existing demo command, fixed names and database volumes remain compatible.

Current implementation context: [SHADi contract](shadi-verifier.md),
[MCP limits](mcp-mediation.md), [architecture](../architecture.md), and
[NOA enforcement overlay](../../demos/docker-compose/noa/app/sample-overlay/ENFORCEMENT.md).
