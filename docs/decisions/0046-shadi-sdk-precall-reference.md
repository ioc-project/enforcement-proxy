# 0046 - SHADi SDK pre-call reference

**Status:** Accepted - 2026-10-20, Rafael requested fixes for the SHADi demo and parity with Envoy authorization.
**Amends:** [0042](0042-observe-correlation-ids-travel-as-registered-extra-keys.md), extending the same pre-call event reference to the trusted SHADi sender.

## Context

The NOA custom SHADi messenger bypasses the SDK's HTTP A2A instrumentor. A task
span alone does not emit the pre-call `tool.started` carrying the held input.
Referencing its unfinished parent therefore leaves the CE waiting for context.
Envoy already forwards the SDK pre-call event ID through the registered CF key.

## Decision

Instrument the demo's custom transport boundary using the SDK's native runtime
event builder/emitter. Publish exactly one `tool.started` with the actual held
input before starting the decision budget. Govern that event's current task span.
This is custom-transport instrumentation, not a fabricated A2A wire event.

Forward only its optional `precall_event_id` through private IPC, trusted Rust
metadata and the Go adapter as `ioc.observe.precall_event_id`. Validate the bounded
ID; retain legacy reference behavior when no instrumented session/span exists.
If an active SDK session cannot emit its pre-call event, do not send. No content
is published by reusable enforcement or placed in CF metadata.

## Compatibility and qualification

Old requests omit the new field and remain valid. Deploy the Go adapter before
new hosts; older strict decoders reject the field. The CE must support the registered
pre-call reference and OXP realtime event reads for this fast lookup. Local end-to-end
qualification names its CE image separately; the current published `latest` image
and the newer local realtime candidate are not interchangeable evidence.
