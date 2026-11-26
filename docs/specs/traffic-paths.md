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
| Agent-to-LLM | Configured visible HTTP at Envoy; selected OpenShell HTTP/1.x requests in local experiments (LLM release scope remains Proposed); opaque TLS is excluded |
| Tool/MCP requests | Configured visible HTTP; no general MCP message classification claim |
| Agent callbacks and replies | Only the configured direction/route; response callbacks finalize evidence, not a second automatic decision |

The Envoy route table supplies protocol, item kind, MAS and configured peer IDs. `item_kind` accepts only
`l9_message` or `tool_call`; the core sends that classification to CF. This is an operator assertion,
not semantic payload parsing. Caller headers cannot replace configured IDs. The HTTP filter binds
the source to a validated certificate's exact URI SAN and the destination to Envoy's resolved
cluster before CF and before forwarding. The explicit local insecure mode skips only source
authentication. Operator-managed outbound may instead select the explicit
[protected local-workload mode](enforcement-contract.md#istio-local-outbound-identity), with per-Pod approval
and native connection origin; bounded integrated Kubernetes identity qualification
is recorded in the contract, with production CF/CE and CFN audit transport qualification separate. See [binding requirements](enforcement-contract.md#the-key-registry).

The [automatic setup flow](adapter-setup.md) generates this explicit route table for supported
Docker/Compose and Kubernetes applications from deployment-supplied IDs and connection settings. It uses no CFN
registry lookup or SDK/SCOPE correlation. Its local generation gate must also pass before CF and
before forwarding, including when CF failure posture is fail-open. See the
[sidecar gate contract](enforcement-contract.md#envoy-sidecar-generation-gate).

## Interception modes

Envoy supplies inbound/outbound listeners and the explicit route table. SHADi's demonstrated
steering form is caller repointing. ADR 0045 replaces the proxy-owned supervisor with
OpenShell. Its supervisor terminates and selects configured HTTP/1.x egress, invokes authenticated
middleware before forwarding and owns the denial response. See the
[OpenShell contract](openshell-middleware.md) for its separate identity, visibility and scope limits.

## Local deployment selection

[ADR 0045](../decisions/0045-december-releases-sidecar-and-openshell-shadi-follows.md) commits
Kubernetes/Envoy and OpenShell, including AgentBridge A2A/MCP on OpenShell, for December.
SHADi remains implemented for a later release. [ADR 0021](../decisions/0021-the-mediation-adapter-is-the-only-per-flavor-component.md)
keeps the Go mediation core shared in process. [ADR 0047](../decisions/0047-cfn-only-audit-without-proxy-persistence.md)
removes the dedicated mediation-core service and local audit database; adapters deliver directly to CFN.
The [local Compose workflow](../../deployments/compose/enforcement-proxy-runtime/README.md)
contains controller and adapter component recipes. The installation environment
selects `RUNTIME_ADAPTER=envoy|shadi|openshell` and the canonical identity file. Native Compose inputs supply
the application context; the backend descriptor is internal generated state. The controller
generates routes, credentials and application/host settings, and reloads authoritative inputs.
The runtime launcher accepts no owner-authored setup JSON, manual SidecarSpec or SHADi registry.
The [generic setup CLI](../../cli/README.md) wraps native Compose enrollment and Kubernetes Helm
installation with bundled assets and published images, optional CF/SCOPE provisioning and optional
CE management. It needs no source checkout for image-based setup. Application workloads,
transport integration and adapter prerequisites remain owner inputs; the CLI ships no demo profiles.

The [NOA demo](../../demos/docker-compose/noa/README.md) has its own
`ADAPTER=shadi|envoy|openshell` selector, defaulting to Envoy. Unlike the standalone runtime,
its launcher replaces the previous NOA workload path on `up`, retaining
the shared CF/SCOPE infrastructure. CFN owns stored audit history. SHADi
uses trusted SLIM hosts; Envoy uses ordinary HTTP A2A agents and authenticated
routes. OpenShell keeps native HTTP clients in supervised sandboxes and uses the shared middleware.
These are alternative paths, not filters stacked on the same request.

## How the proxy gets in-path

In the automatic Docker deployment, the owner supplies canonical MAS/member IDs and external
provider IDs for supported connection
settings. The controller reads the normalized Compose model and generates listeners, routes,
rewrites, upstream clusters, SidecarSpec identities, mTLS credentials and application connection
overrides. Its route count follows discovered supported connections. It supports A2A HTTP,
MCP HTTP `tools/call` and OpenAI-compatible HTTP connections;
an unsupported or unidentified destination cannot acquire a fallback identity.

The controller recreates selected workloads to apply identity and connection settings. It qualifies
actual image IDs, per-instance startup receipts, healthy containers, protected mounts, generated
identity values and topology before renewing its bounded generation gate. One manifest can manage
multiple independent MAS installations; each owns a separate Compose project and gateway/verifier.
Scaled instances share their declared logical ID and receive distinct physical credential bindings.

The automatic Kubernetes deployment uses native per-workload Istio Envoy
injection for supported HTTP paths, generated SHADi hosts and a per-MAS verifier, or experimental
native OpenShell sandboxes with authenticated middleware. Protected
identity ConfigMaps select exact owners. The controller creates the adapter profiles, credentials
and bindings; manual approvals and Compose-derived Kubernetes gateways are removed.

The [NOA Docker](../../demos/docker-compose/noa/README.md) and
[NOA Minikube](../../demos/mini-kube/noa/README.md) demos use this automatic workflow
with independent native topology. Explicit onboarding captures canonical IDs, while
existing-MAS adoption requires the complete owner artifact. Historical qualification
retains its original scope; named Envoy/SHADi/OpenShell campaigns are recorded in those guides.
Independent [example-mas Docker](../../demos/docker-compose/example-mas/validation.md) and
[Minikube](../../demos/mini-kube/example-mas/validation.md) runs add external-onboarding and scoped
lifecycle evidence, including Docker adapter switching. They do not complete the full live
acceptance matrix or qualify every adapter transition.

Unsupported protocols and opaque HTTPS are recorded as coverage limitations. Neither environment
can claim full activation from incomplete qualification. Unit tests and offline rendering verify
implementation behavior; the [setup contract](adapter-setup.md) and Beads `lqyw` retain the separate
live Docker/Minikube acceptance requirements.

## Trace propagation alongside mediation

Standalone legacy Go/Wasm chains retain missing-traceparent generation. Operator-managed Istio
chains preserve original carriers and use a native bridge for the HCM active trace/span IDs when
the HTTP carrier is absent. Go consumes and strips the bridge headers without inventing sampling
flags or a wire carrier; the router performs authoritative propagation. Native Observe activities
retain their application-owned references. See [transport correlation](tracing-contract.md#envoy-transport-correlation).
Trace identity is used in CF submission and audit. No current adapter emits traces into CF
ingestion; propagation is not export and does not provide CF the held message body.

## Boundaries / needs design

The Go adapters do not intercept opaque TLS or CONNECT. OpenShell owns TLS termination for its
selected inspected HTTP/1.x routes; that profile does not cover arbitrary encrypted egress.
SLIM is handled as an endpoint rather than network ciphertext interception. The trusted SHADi
sender host authorizes A2A before transport; that profile has no external receiver gate or
governed agent-to-LLM HTTPS.
The [native MCP/SLIM relay](mcp-mediation.md) is retired. NOA SHADi separately authorizes
experimental native MCP `tools/call`; initialization/discovery and LLM remain ungoverned.
NOA Envoy mediates configured MCP/LLM HTTP requests. L9 group traffic remains deferred.
Cilium is an unproven mediation target; eBPF is not an implemented mediation adapter.
Containment can restrict where bypassed traffic goes but does not create mediation coverage.
