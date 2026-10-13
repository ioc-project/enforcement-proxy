# NOA Envoy Full Request Coverage

## Requirements and boundary

The demo builds one MAS from `oxp-sample-apps/noa-trip-planner-a2a` and preserves
its moderator, three specialists and MCP tools. The other `noa` and
`noa-trip-planner` samples are independent applications that this demo does not use.
The upstream A2A HTTP/mTLS transport changes are in
[PR #40](https://github.com/cisco-eti/oxp-sample-apps/pull/40), tested at `90e3982`.
The business logic and native `main`/`mcp-server` entrypoints remain upstream-owned.

The UI is the demo interface. It calls the MAS API directly and has no policy,
instrumentation, mTLS credentials or Envoy configuration.
Enforcement applies to calls emitted by the MAS:

| Call | Configured paths | Source |
|---|---|---|
| A2A send/stream | 6 | Moderator to schedule, itinerary and concierge |
| MCP call/control | 6 | Each specialist to the MCP server |
| LLM chat completions | 4 | Moderator and three specialists to the gateway |

A blocked or failed-closed call must not reach its protected destination.
This covers configured HTTP traffic, not arbitrary protocols or bypass paths.

The retained SHADi profile uses its existing ingress/A2A adapter. MCP/LLM remain
direct there; the rebuilt profile has not received full live qualification.
Use `make demo name=noa adapter=<envoy|shadi|none> infra=docker`.

## Configuration and evidence contract

The demo owns [Envoy YAML](../../demos/docker-compose/noa/envoy/envoy.yaml) and
[sidecar YAML](../../demos/docker-compose/noa/envoy/sidecar-spec.yaml).
One internal authenticated listener on `8444` selects `mediation.outbound`.
Its 16 exact routes bind source certificate URI SANs to fixed destinations and
clusters. No inbound listener, ingress route, readiness forwarding bypass or
host API port belongs to this Envoy profile.

Retain downstream mTLS, verified gateway HTTPS, Wasm -> Go -> router order,
exact rewrites and no catch-all forwarding route. Tests compare the forwarding
paths against the mediation table. The shared preparer binds MAS/gateway values
and provisions development credentials; it does not construct the topology.

CF remains real and owns CE orchestration. The Go filter uses the published
reference-only `GetDisposition` request and fails closed within its configured
decision timeout. The shared audit service is `mediation-core`; Envoy appends
final records to `mediation-core:8081`. Its command is `ioc-mediation-core`
(renamed in commit `427e799`), packaged as `ioc-scaling-enforcement-mediation`.
Ports and audit/BFF behavior are unchanged.

The NOA Envoy Compose disables the Fake CE OXP URL, policy file and policy mount.
Its deterministic fixture allows unarmed trace references and blocks references
armed through `POST /demo/decisions/block`. No extra content profile or
`config/fake-ce/compose.yaml` exists. The deferred policy belongs in
`config/fake-ce/policy.json`.

The MAS exports native Observe telemetry to the OTel Collector/OXP.
Envoy and the UI do not publish proposals or read OXP. The normal native
instrumentation and the decision fixture are separate evidence paths.

## Runtime qualification

The latest outbound-only qualification on 2026-10-12 used MAS image
`sha256:ce66025602c70941074404696ff40886efd4d50f5e49dbe0b6fd9ab8ac7f7271`.

The real UI-to-MAS request delegated to all three specialists and executed native
MCP tools and LLM calls. It completed in 22.23 seconds with 230 Observe spans,
A2A sent/received 3/3, LLM started/completed 25/25 and 14 MCP sent events.
Evidence under ignored `integration-results/noa/`:
`noa-clean-06c70cc3-c374-4d2f-97a7-18013e354030/evidence.json`.

The controlled driver reused the deployed Envoy image, Go/Wasm libraries,
certificates and 16 exact routes. It replaced cluster upstream endpoints with
an isolated recorder for transport qualification. All 48 ALLOW/BLOCK/CF-outage
cases passed: 48 correlated final audits, 16 independent ALLOW executions and
zero BLOCK/outage executions. Dropped records, delivery failures and pending
journal queue metrics were zero. The driver restored CF, removed its test
resources and left production Envoy configuration unchanged.
Evidence: `noa-integration-8300faac-5c0e-4a8a-bdfb-a90d556c16df/evidence.json`.

These runs qualify the MAS/Envoy path before the shared audit-service rename.
The renamed command/image passed the Go suite, 182 Python tests (one skip), Docker
build and Compose/Helm checks. No live redeployment with renamed services has
been qualified. Successful image construction is not a live-service result.

Earlier ingress, 17-route and proposal-wrapper runs describe removed topology.
Their evidence remains in Git history and local result directories; it does not
extend the coverage claimed for the current 16-route configuration.

## Native content and fixture requirements

Evaluation by content is the next workstream, after transport enforcement.
The current Fake CE does not evaluate credential requests or
`restricted_schedule.txt`. Existing policy JSON and inactive resolver experiments
are not active configuration or verified content enforcement.

Native Observe can retain request/tool content in execution traces. That does
not establish that the CE can resolve the exact held request before dispatch.
The published CF contract carries a reference rather than the request body.
Pre-decision content availability and reference mapping remain unresolved.
Do not add UI instrumentation or proxy/Envoy publication to bridge that gap.

## Limits

The result establishes deterministic ALLOW/BLOCK/failure behavior for configured
MAS HTTP calls. It does not qualify CASA, semantic content evaluation, universal
non-bypassability, arbitrary HTTPS interception, response-content authorization,
production sandboxing or all-pairs A2A.
Audit delivery remains best effort. Profile switching and shutdown preserve data volumes.

See the [demo guide](../../demos/docker-compose/noa/README.md),
[SHADi contract](shadi-verifier.md) and [architecture](../architecture.md).
