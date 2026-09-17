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

The route table supplies protocol, item kind, MAS and peer identity. `item_kind` currently accepts
free text and the sample uses `http`, which is not a valid registered semantic item kind. This is
an implementation/configuration gap tracked by `-slj`, not the intended vocabulary.

## Interception modes

Envoy supplies inbound/outbound listeners and the explicit route table. AgentBridge's demonstrated
steering form is caller repointing. Supervisor design is transparent netns redirect only (ADR 0017),
not environment-variable delegation. Its implementation and explicit block response remain open.

## How the proxy gets in-path

See [architecture](../architecture.md#how-the-proxy-gets-in-path). Production Kubernetes injection
is not implemented by the local Compose example. A deployment-only adoption claim requires a test
with the target workload, the actual redirect/injection and the supported visibility boundary.

## Trace propagation alongside mediation

The Go HTTP filter preserves/creates traceparent and the composed Rust Wasm extension can create a
missing header. Trace identity is used in CF submission and audit. No current adapter emits traces
into CF ingestion; propagation is not export and does not provide CF the held message body.

## Boundaries / needs design

TLS interception, CONNECT and other opaque transports remain out of scope. SLIM is handled as an
endpoint rather than network ciphertext interception. The relay covers no agent-to-LLM HTTPS.
MCP over SLIMRPC and L9 group traffic require their own implementation/evidence; groups are deferred.
Cilium is an unproven mediation target; eBPF is not an implemented mediation adapter.
Containment can restrict where bypassed traffic goes but does not create mediation coverage.
