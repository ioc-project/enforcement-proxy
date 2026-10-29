# Spec — Traffic paths

“All communication” means configured traffic that actually traverses a supported, payload-visible
adapter. It does not include bypass paths, opaque application TLS or protocols without a tested
adapter. The target is L9 conversations and tool calling; current HTTP code selects routes rather
than semantically parsing these interaction classes.

## What is mediated

Each adapter identifies an item and its peer, holds it, calls the shared core, and applies the
result before upstream execution. HTTP requests and SLIMRPC A2A messages are different transport
units. A successful test of one does not establish semantic or protocol coverage of another.

## In-scope HTTP paths

| Target traffic class | Current condition for HTTP mediation |
|---|---|
| Agent-to-agent, including A2A over HTTP | Explicit configured route and visible HTTP |
| Agent-to-LLM | Visible HTTP at Envoy; opaque provider HTTPS is not intercepted |
| Tool/MCP requests | Configured visible HTTP; no general MCP message classification claim |
| Agent callbacks and replies | Only the configured direction/route; response callbacks finalize evidence, not a second automatic decision |

The route table supplies protocol, item kind, MAS and configured peer IDs. `item_kind` accepts only
`l9_message` or `tool_call`; the core sends that classification to CF. This is an operator assertion,
not semantic payload parsing. Caller headers cannot replace configured IDs. The HTTP filter binds
the source to a validated certificate's exact URI SAN and the destination to Envoy's resolved
cluster before CF and before forwarding. The explicit local insecure mode skips only source
authentication. Operator-managed outbound may instead select the explicit
[protected local-workload mode](enforcement-contract.md#istio-local-outbound-identity), with per-Pod approval
and native connection origin; bounded integrated Kubernetes identity qualification
is recorded in the contract, with production CF/CE and secure-journal gates separate. See [binding requirements](enforcement-contract.md#the-key-registry).

## Interception modes

Envoy supplies inbound/outbound listeners and the explicit route table. AgentBridge's demonstrated
steering form is caller repointing. Supervisor design is transparent netns redirect only (ADR 0017),
not environment-variable delegation. Its implementation and explicit block response remain open.

## Local deployment selection

[ADR 0035](../decisions/0035-proposed-delivery-sequencing.md) commits two delivery flavors:
AgentBridge/SLIM and Kubernetes/Envoy. [ADR 0021](../decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)
keeps the core shared; `ioc-mediation-core` owns the journal/database and is not a second adapter.
The [local Compose workflow](../../deployments/README.md#enforcement-runtime-compose-opt-in)
selects one adapter per project, with shared PostgreSQL/mediation-core services. Envoy owns the
Go/Wasm installers and HTTP test upstream; AgentBridge does not require them.

Use `make dev adapter=envoy|shadi action=up|config` for the public workflow.
Direct script callers can still select `RUNTIME_FLAVOR=envoy|agentbridge` in
`integration.env` or the shell; the public Make adapter takes precedence.
Stop the current project with `down` before switching. Raw Compose profiles are
additive and do not enforce mutual exclusion; the launcher checks existing adapter containers.
This local packaging rule is not an architectural prohibition on distinct adapters serving
different traffic paths. The [single-application requirement](enforcement-rules.md#correctness-requirements)
still applies to each logical mediation; composing both on the same path needs explicit ownership.

The [NOA demo](../../demos/docker-compose/noa/README.md) has its own
`ADAPTER=shadi|envoy` selector, defaulting to Envoy. Unlike the standalone runtime,
its launcher replaces the previous NOA workload path on `up`, retaining
the shared CF/OXP/mediation-core/database/Explorer and stored audit history. SHADi
uses trusted SLIM hosts; Envoy uses ordinary HTTP A2A agents and authenticated
routes. These are alternative paths, not filters stacked on the same request.

## How the proxy gets in-path

The NOA Compose Envoy profile repoints upstream MAS A2A/MCP/LLM clients to one internal
mTLS listener on `8444`, with 16 `mediation.outbound` routes. The UI calls the MAS
directly. No ingress listener or host MAS API port belongs to that profile.
See [NOA coverage and qualification](../../demos/docker-compose/noa/README.md).

The [NOA Minikube demo](../../demos/mini-kube/noa/README.md) instead uses
operator-managed Istio inbound filters for the three specialist A2A edges and
the Compose-derived gateway for MCP/LLM. The operator is an optional component
of the proxy Helm chart; the demo installs an operator-only release with external
Istio and a qualified artifact bundle. These steering paths need separate
runtime evidence even though they share route identities and the Go core.

See [architecture](../architecture.md#how-the-proxy-gets-in-path). Production Kubernetes injection
is not implemented by the local Compose example. A deployment-only adoption claim requires a test
with the target workload, the actual redirect/injection and the supported visibility boundary.

## Trace propagation alongside mediation

Standalone legacy Go/Wasm chains retain missing-traceparent generation. Operator-managed Istio
chains preserve original carriers and use a native bridge for the HCM active trace/span IDs when
the HTTP carrier is absent. Go consumes and strips the bridge headers without inventing sampling
flags or a wire carrier; the router performs authoritative propagation. Native Observe activities
retain their application-owned references. See [transport correlation](tracing-contract.md#envoy-transport-correlation).
Trace identity is used in CF submission and audit. No current adapter emits traces into CF
ingestion; propagation is not export and does not provide CF the held message body.

## Boundaries / needs design

TLS interception, CONNECT and other opaque transports remain out of scope. SLIM is handled as an
endpoint rather than network ciphertext interception. The trusted sender host authorizes
A2A before transport; there is no external receiver gate or governed agent-to-LLM HTTPS.
The [native MCP/SLIM relay](mcp-mediation.md) is retired. NOA SHADi separately authorizes
experimental native MCP `tools/call`; initialization/discovery and LLM remain ungoverned.
NOA Envoy mediates configured MCP/LLM HTTP requests. L9 group traffic remains deferred.
Cilium is an unproven mediation target; eBPF is not an implemented mediation adapter.
Containment can restrict where bypassed traffic goes but does not create mediation coverage.
