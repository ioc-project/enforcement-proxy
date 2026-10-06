# Spec — Enforcement Rules

The proxy applies CF dispositions. It does not evaluate local policy, select CEs or read fabric
context. The Envoy HTTP adapter and AgentBridge A2A/SLIMRPC and native MCP/SLIM profiles
use the Go mediation core, with transport-specific lifecycle and denial handling.

## The loop

1. Select a configured, visible interaction and hold it before upstream execution.
2. Submit references and registered metadata to CF. Message bytes remain audit capture only.
   The [activity-span target](enforcement-contract.md#activity-span-reference-target) preserves
   the application's trace/span pair; application/OXP evidence must be ready before authorization.
   The published CF payload carries the trace/span pair and all three configured identities.
3. Wait within one configurable deadline covering connection wait/dial, the CF round trip and
   its internal CE work. The current development default is 2s; an earlier caller deadline wins.
4. Apply allow/block or the static failure posture. Unsupported actions fail explicitly.
5. Finalize evidence when the adapter can report the transport outcome; enqueue asynchronously.

The proxy emits no pre-decision activity evidence. Content-aware decisions require the application
evidence path in [ADR 0036](../decisions/0036-cfn-enforcement-contract-v1.md) before step 3.
Post-apply evidence must not be confused with pre-decision input. SLIM message framing avoids HTTP
stream reassembly but still has memory, crypto, serialization, scheduling and relay costs.

## Dispositions

| Result | Apply | Current HTTP response | Evidence |
|---|---|---|---|
| CF allow | Forward original item while transport and peer binding remain valid | Upstream response | `allowed`, attempted/completed upstream |
| CF block | Explicit denial, no upstream | Local 403 | `blocked`, upstream not called |
| CF failure, fail-closed | Explicit denial, no upstream | Local 403 | `degraded`, posture and trigger; no invented CF verdict |
| CF unavailable/timeout, explicit fail-open | Forward original item | Upstream response | `degraded`, posture/trigger and upstream state |
| CF validation, authorization or contract error | Reject under either posture | Local error | `degraded`, upstream not called |
| Local metadata or peer-binding failure | Explicit denial regardless of failure posture | Local 403 | `degraded`, `local_validation`, upstream not called; retain CF allow if already returned |
| Cancellation/teardown before an allowed or fail-open invocation | Do not invoke upstream or resume a destroyed transport | No upstream response | `degraded`, `canceled_before_upstream`, upstream not called; retain returned CF disposition |
| Modify/inject/unknown | Explicit unsupported failure | Local 502 | `unsupported`; never silently treated as allow/block |

SLIM requires an explicit transport-native denial; a timeout or silent non-delivery is not a block.
A2A uses a failed task with a message. The [native MCP profile](mcp-mediation.md) uses a
matching-ID tool error result for a CF block and a JSON-RPC error for CF/unsupported failures.
Its tests are separate from A2A; group semantics still require separate proof. The supervisor's block form remains unresolved (`-x8v`).

## Correctness requirements

- Exactly one component applies the decision for each logical mediation. Model cancellation,
  teardown and finalization explicitly; never resume or reply after transport destruction.
- Decision errors are distinct from a CE block. Classify timeout, unreachable CF, unresolved
  reference and other CF errors. Static failure posture does not inspect content.
- Enforce bounds on held/captured data and document oversize behavior. Audit truncation does not
  imply upstream truncation or establish a complete content input for policy evaluation.
- Independent upstream instrumentation must confirm zero invocations on denied paths. An audit
  field alone is not independent proof of a block.
- The final journal is best effort, with bounded volatile buffering. Retries reuse the audit ID;
  records can be lost, including block records. See [request log](request-log.md).
- Transport identity and the decision subject must match the actual routed peer; caller-provided
  metadata is not authenticated identity merely because it reached an adapter.
- Modify/inject remain deferred. Future semantics must specify content, ordering and attribution;
  no current adapter may claim them.

## Not yet specified

CF-published activity references, exact-pair evidence resolution and held-request integrity;
production deadline/SLO; supervisor block form.
The first-release evidence-loss posture is the bounded best-effort profile accepted in
[ADR 0029](../decisions/0029-the-audit-journal-is-an-rpc-not-a-shared-database.md#operational-profile--accepted-2026-09-22);
any crash-durable guarantee remains a separate future decision. HTTP peer/route binding is specified
in the [enforcement contract](enforcement-contract.md). The published request is usable
for adapter development today. Use generated CF types, not invented replacement stubs of its schema.
