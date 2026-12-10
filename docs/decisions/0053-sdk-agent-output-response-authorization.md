# 0053 — Use SDK agent output for A2A response authorization

**Status:** Accepted — 2026-11-27, by Rafael Silva's instruction to implement the proxy and Demo CE changes and qualify NOA Compose without SDK/CFN changes or pushes.
**Supersedes:** The response evidence publication and unchanged-Demo-CE approach in [0052](0052-envoy-a2a-json-response-delivery.md). Its buffering, informational-header fence and response-delivery audit semantics remain in force.
**Tracking:** `tbe5`.

## Contract update, 2026-12-09

[CF #197](https://github.com/ioc-project/cognition-fabric/pull/197) introduced typed direction.
Both submissions now use the initiating caller and callee IDs. The response carries A2A
and RESPONSE. The compatible Demo CE evaluates the delivery rule from callee to caller.
This updates the original identity convention recorded below.

## Original decision

The SDK owns evidence. Envoy no longer publishes response spans or `tool.started`/`ioc.a2a.deliver_response` events. It holds the complete uncompressed JSON response and calls the unchanged CFN GetDisposition RPC with the reversed canonical agent pair, the original SDK request trace/span and session/event/message references, plus registered `ioc.enforcement.phase=a2a_response`. No body is sent in that request. Request and response audit IDs remain distinct, with an explicit link; their SDK anchor span is intentionally the same.

Demo CE adds `a2a_response_output`. This selector is used only for the explicit response phase, never for a request. A response with no matching output rule fails closed instead of inheriting identity ALLOW or request-input content checks. Unknown nonempty phases fail closed too. CFN forwards the existing extra map unchanged; no protobuf, SDK or CFN implementation changes are needed. The compatible proxy and CE must be deployed together: an older CE may ignore the phase and evaluate the request again. This is not capability negotiation.

The reader verifies the exact SDK `a2a.message.sent`, one matching `a2a.message.received`, the direct server `on_message_send` child span and one direct agent child, then one `topology.node.completed` on that agent span. Realtime event identities bind trace, span, session and message; parent-event and parent-span relationships identify the execution. The completed event's agent name must agree with the server receive and agent span. Its SDK `agent.output` is exposed by SCOPE as `data.output`.

The caller span need not have ended or reached SCOPE: requiring it would deadlock against the held HTTP response. Only completed server spans are needed. The reader never chooses the latest output, compares text to select a candidate, or borrows an ancestor/sibling input. Missing evidence is retried until the CE/caller deadline; contradictory or ambiguous evidence is rejected. The complete bounded session read uses the existing 5000-span/8-MiB limits and realtime listings reject truncation.

## Bounds and limits

`A2A_RESPONSE_HOLD_TIMEOUT` (default 5s) covers response reception and CF wait, independently of request publication; `A2A_RESPONSE_MAX_CONCURRENT` (default 32) bounds held streams. `BOUNDARY_ACTIVITY_ENABLED` is unnecessary for SDK response authorization. `MAX_MEDIATED_BODY_BYTES` and the native informational-header suppression remain mandatory. Timeout, cancellation, missing references, unsupported media and overload never release the original payload. Native stream timeouts still terminate a stalled body between callbacks.

This reader supports the observed non-streaming A2A server shape with exactly one handler and one direct agent execution. Streaming, nested/multiple agent output selection and reused SDK span identities across retries are not qualified. Correlation assumes trusted SDK telemetry; it does not authenticate arbitrary event publishers. `agent.output` covers agent text, not every HTTP header or JSON field. NOA validation compares it independently with the actual held artifact text; general response transformations require further binding work.

## Validation

See [NOA SDK output validation](../validation/noa-sdk-agent-output.md). NOA Compose is the qualification scope of this change; previous Sample/Minikube response evidence belongs to ADR 0052 and does not qualify this reader. SDK and CFN sources/images remain unchanged. Local Demo CE and plugin images are built from the working trees; nothing is pushed.
