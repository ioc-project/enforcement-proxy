# Spec — Enforcement Rules

The proxy applies CF dispositions. It does not evaluate local policy, select CEs or read fabric
context. The Envoy HTTP, SHADi sender authorization and OpenShell middleware adapters
use the Go mediation core, with transport-specific lifecycle and denial handling.

## The loop

1. Select a configured, visible interaction and hold it before upstream execution.
2. Submit references and registered metadata to CF. Message bytes are excluded from `GetDisposition`;
   audit capture and optional boundary OTLP publication are separate paths.
   The [activity-span target](enforcement-contract.md#activity-span-reference-target) preserves
   the application's trace/span pair; application/SCOPE evidence must be ready before authorization.
   The published CF payload carries the trace/span pair and all three configured identities.
3. Wait within one configurable deadline covering connection wait/dial, the CF round trip and
   its internal CE work. The current development default is 2s; an earlier caller deadline wins.
4. Apply allow/block or the static failure posture. Unsupported actions fail explicitly.
5. Enqueue evidence asynchronously. Envoy finalizes a transport outcome; SHADi and OpenShell record
   authorization separately from later sender or middleware response observations.

External-reference routes use application-owned evidence. Optional Envoy boundary routes publish
a completed proposed-activity span before CF evaluation; Collector acknowledgement alone does
not establish CF/CE readiness. Post-apply audit must not be confused with pre-decision input. SLIM message framing avoids HTTP
stream reassembly but still has memory, crypto, serialization, scheduling and transport costs.

## Dispositions

| Result | Apply | Current HTTP response | Evidence |
|---|---|---|---|
| CF allow | Forward original item while transport, peer binding and any configured generation gate remain valid | Upstream response | `allowed`, attempted/completed upstream |
| CF block | Explicit denial, no upstream | Local 403 | `blocked`, upstream not called |
| CF failure, fail-closed | Explicit denial, no upstream | Local 403 | `degraded`, posture and trigger; no invented CF verdict |
| CF unavailable/timeout, explicit fail-open | Forward original item after local validity checks | Upstream response | `degraded`, posture/trigger and upstream state |
| CF validation, authorization or contract error | Reject under either posture | Local error | `degraded`, upstream not called |
| Local metadata, peer-binding or configured generation-gate failure | Explicit denial regardless of failure posture | Local 403 | `degraded`, `local_validation`, upstream not called; retain CF allow if already returned |
| Cancellation/teardown before an allowed or fail-open invocation | Do not invoke upstream or resume a destroyed transport | No upstream response | `degraded`, `canceled_before_upstream`, upstream not called; retain returned CF disposition |
| Modify/inject/unknown | Explicit unsupported failure | Local 502 | `unsupported`; never silently treated as allow/block |

The table describes Envoy's final-record semantics. The [SHADi sender](shadi-verifier.md)
supports only fail-closed: an explicit authorization rejection prevents transport invocation.
Its authorization record keeps applied outcome/upstream invocation unknown; linked replies
are observations, not receiver gates. A silent timeout is not reported as a CF block.
The [OpenShell middleware](openshell-middleware.md) also requires fail-closed. It returns an
allow/deny decision through the pinned upstream contract; the OpenShell supervisor owns forwarding
and the denial response. Middleware errors deny through the generated `on_error: fail_closed`
registration. Response callbacks are observations, not authorization or receiver-execution proof.
Native MCP relay enforcement is retired; group semantics remain outside this implementation.

The Docker/Envoy [automatic setup](adapter-setup.md) always supplies the local generation gate.
Expiry, revocation or replacement prevents both a new CF submission and release of a pending allow.
The filter keeps decision-time identities in final evidence. Automatic SHADi setup also requires
matching verifier and trusted-host gates under its [sender contract](shadi-verifier.md).

## Correctness requirements

- Exactly one component applies the decision for each logical mediation. Model cancellation,
  teardown and finalization explicitly; never resume or reply after transport destruction.
- Decision errors are distinct from a CE block. Classify timeout, unreachable CF, unresolved
  reference and other CF errors. Static failure posture does not inspect content.
- Enforce bounds on held/captured data and document oversize behavior. Audit truncation does not
  imply upstream truncation or establish a complete content input for policy evaluation.
- Independent upstream instrumentation must confirm zero invocations on denied paths. An audit
  field alone is not independent proof of a block.
- Final CFN audit delivery is best effort, with bounded volatile buffering. Retries reuse the audit ID;
  records can be lost, including block records. See [request log](request-log.md).
- Transport identity and the decision subject must match the actual routed peer; caller-provided
  metadata is not authenticated identity merely because it reached an adapter.
- Modify/inject remain deferred. Future semantics must specify content, ordering and attribution;
  no current adapter may claim them.
- Enforcement is request-only for the December release (Jean, 2026-10-29, `goak.17`). CF judges
  the held request before execution. Model and tool responses may be captured for audit, but no
  response is withheld pending a decision, and audit capture must not be described as response
  enforcement. A pre-delivery response gate (which needs a new CF contract) or post-hoc CE
  evaluation (which cannot stop the first delivery) is future scope.

## Not yet specified

CF activity references are published; Rafael confirmed
pre-decision evidence and exact call/session binding complete (`2my.4`, `3aam`), followed by
configurable timeout and NOA measurements (`2my.6`) on 2026-10-28. Area KPI targets remain
separately tracked in `j5d`.
The first-release evidence-loss posture is the bounded best-effort profile accepted in
[ADR 0047](../decisions/0047-cfn-only-audit-without-proxy-persistence.md);
any crash-durable guarantee remains a separate future decision. HTTP peer/route binding is specified
in the [enforcement contract](enforcement-contract.md). The published request is usable
for adapter development today. Use generated CF types, not invented replacement stubs of its schema.
