# Spec — Legacy SLIM relay mediation

The replacement AgentBridge flavor is the upstream SHADi
[sender verifier](shadi-verifier.md), selected by
[ADR 0039](../decisions/0039-shadi-sender-verifier-replaces-slim-relay.md).
The sections below describe the retained Go relay and its historical qualification
contract, not the replacement's capabilities. Relay removal is pending real CF/OXP
demo qualification. Envoy is unaffected. The replacement has no external receiver
authorization gate or native-MCP enforcement.

Previous design: the AgentBridge is a legitimate SLIM endpoint terminating sessions on both sides
and relaying after a CF decision. Go and SLIM bindings are selected by ADR 0030. The AgentBridge
runtime and its A2A implementation are in main.
Historical upstream investigations in ADR 0025 are dated evidence, not current upstream guarantees.

## What is mediated

The first integration profile covers point-to-point A2A submissions over SLIMRPC. The separate
[MCP profile](mcp-mediation.md) uses native JSON-RPC over SLIM, matching upstream APIs; MCP
over SLIMRPC is not implemented. Its tools-only scope and evidence are independent from A2A.
Group L9 episodes are deferred.
Agent-to-LLM HTTP(S) does not enter the relay and is outside its coverage (ADR 0019).

## Naming and registration

The demo repoints the caller to the bridge, which connects to the configured destination.
Controller routing of an existing governed name is not established by this configuration.
Source/destination identity submitted to CF must match the authenticated session and actual target;
caller labels alone do not establish either fact. Inspect and validate this when promoting demo code.

## Topologies

### Point-to-point — A2A/SLIMRPC and native MCP/SLIM *(December bar)*

Two sessions, one mediation core: receive the item, submit references to CF, and forward unchanged
only on allow. This is endpoint participation, not interception of MLS ciphertext. A2A demo evidence
does not imply MCP support. Name the exact SLIM/bindings versions and platform in any runtime proof.

### Group channels — L9 episodes *(deferred past December)*

A future hub/moderator needs group membership, plaintext access, explicit denial signalling and
ordering semantics. Source investigations indicate moderators participate and possess keys;
do not repeat the retired non-participating-moderator claim. No group runtime is established here.

## Mediation modes

In the retained relay implementation, hosted AgentBridge was a deferred mode inside AGNTCY's separate
`agentbridge` above MLS, gated on a supported extension seam. It is cooperative, and the recorded
SHADI sandbox precondition is upstream-version dependent. Go relay feasibility does not prove a
hosted integration exists. See ADR 0026.

## Admission control and non-bypassability

Non-bypassability is unproven. ADR 0025 could not establish the subscription ACL required by the
strong design claim. Caller repointing demonstrates a route, not mandatory admission or inability
to reach a different SLIM node. `-t5u` and `-8gt` retain the validation work. Do not turn the absence
of a current test into a claim about every upstream release.

The controlled MCP gate uses one SLIM routing node for the caller, AgentBridge and destination.
Its mediated allow/block/CF-failure paths pass with distinct logical identities and credentials.
It proves relay behavior, not network isolation or the upstream SLIM subscription-ACL claim.

MLS termination exposes plaintext to the enforcement domain. `-02j.4` tracked the security review
of that trust boundary, session identity and key lifecycle. The bead was closed on owner instruction
without a review or sign-off, so the release obligation remains unsatisfied.

## The optional containment layer

SHADI containment is optional for relay mode and remains separate from the AgentBridge. The current
SRE demo starts a dedicated SHADI-backed containment runner for its contained beat. It constrains
reach, does not inspect/mediate agent-to-LLM HTTPS, and produces no CF disposition or proxy audit
record for rejected egress. Hosted mode has a different recorded sandbox precondition.

## Dispositions on SLIM

Allow forwards unchanged; block returns an explicit protocol-native denial and makes no upstream
call. A2A uses a failed-task event; MCP tool calls use a matching-ID result with `isError: true`
(see [MCP semantics](mcp-mediation.md#enforcement-and-evidence)). Neither can report a CE
reason that the current CF response does not carry. CF failure must be distinguishable from a CE
block in audit evidence. Unsupported dispositions fail explicitly. MCP denial has its own bounded profile and tests; group denial remains unspecified.

### Attribution of injected messages

Modify/inject are deferred. Future messages must carry explicit fabric attribution and causality;
current code must not invent them or reinterpret unsupported actions.

### Buffering and latency

Discrete framing does not remove memory or processing costs. Budget receive/decrypt, binding calls,
serialization, scheduling, CF and relay latency. Define maximum item size, cancellation and native
resource ownership in the adapter. A successful darwin/arm64 compile is not a Linux container or
concurrency/lifecycle test.

## Correlation

Preserve a valid trace context when the protocol supplies one. Define generation/propagation when
absent. Do not quietly replace a W3C trace ID with an A2A message ID and claim trace parity.
The runtime preserves or generates W3C trace identity using SLIM metadata, including on MCP;
message IDs are not trace IDs. CF's published payload now preserves the trace/span pair.
A2A prefers `metadata.observe.traceparent`; MCP prefers `params._meta.traceparent` over the
SLIM transport context. Resolving the corresponding decision evidence remains with CF/CE/OXP.

## What the submitted item must carry

Use the [registered metadata](enforcement-contract.md#the-key-registry): transport, item kind,
SLIM source/destination/session and optional channel/episode where applicable. The current CF
request remains reference-only. No content in `extra`; no destination label masquerading as a
validated name triple. The shared client validates required transport, registered value grammars
and conditional SLIM addressing. Matching those values to authenticated peers remains an adapter
and deployment responsibility; the local A2A compatibility mode accepts non-MLS sessions and
bypasses native source checks.

## Open

Live integration proof, authenticated subject/target binding, MLS review, cancellation and resource
ownership, bounds, content/item input to CF, MCP qualification beyond its tested profile and admission/steering validation.
`-02j.11` tracks separating the local A2A compatibility listener from the MCP MLS-policy switch;
until then, `SLIM_REQUIRE_MLS=false` has protocol-dependent behavior and is demo/test-only.
See [demo profiles](../demos/scenario_oct_20.md) and Beads for state and ownership.
