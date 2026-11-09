# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""SHADi-only runtime governance helpers; not part of the Envoy runtime."""
import asyncio
import json
import os
import math
import re
import time

from opentelemetry.propagate import inject

SPECIALISTS = ("schedule_agent", "itinerary_agent", "concierge_agent")
IDENTITIES = ("noa-caller", "noa-moderator", *["noa-" + n.replace("_", "-") for n in SPECIALISTS])


class EnforcementDenied(RuntimeError):
    pass


DECISION_DEADLINE_HEADER = "x-ioc-decision-deadline-ms"


class DecisionBudget:
    """One local monotonic budget with an absolute cross-process carrier."""
    def __init__(self, seconds):
        self.deadline_ms = int((time.time() + seconds) * 1000)
        self._deadline = time.monotonic() + seconds

    @classmethod
    def start(cls):
        value = os.getenv("NOA_DECISION_TIMEOUT", "2s")
        units = {"ns": 1e-9, "us": 1e-6, "µs": 1e-6, "ms": 1e-3, "s": 1, "m": 60, "h": 3600}
        parts = list(re.finditer(r"(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)", value))
        if not parts or "".join(p.group() for p in parts) != value:
            raise ValueError("Invalid NOA_DECISION_TIMEOUT duration")
        seconds = sum(float(p.group(1)) * units[p.group(2)] for p in parts)
        if not math.isfinite(seconds) or seconds <= 0:
            raise ValueError("NOA_DECISION_TIMEOUT must be positive")
        return cls(seconds)

    def remaining(self):
        remaining = min(self._deadline - time.monotonic(), self.deadline_ms / 1000 - time.time())
        if remaining <= 0:
            raise TimeoutError("NOA decision deadline expired; request not sent")
        return remaining


class Governance:
    def __init__(self, identity, *, tls=True):
        if identity not in IDENTITIES:
            raise ValueError("Unknown NOA transport identity")
        self.identity = identity

    async def reference(self, destination, body, *, method="POST", path="", parent="", budget=None):
        """Return the traceparent of the activity being governed. Nothing is published: the CE
        reads the session's context from OXP, so this is only a reference to the active span."""
        budget = budget or DecisionBudget.start()
        budget.remaining()
        if len(body) > 65536:
            raise ValueError("Mediated request exceeds 64 KiB")
        # Body-bearing operations must remain valid JSON. Session control has no body.
        json.loads(body.decode() if body else json.dumps({"method": method, "path": path}))
        carrier = {}
        inject(carrier)
        if parent:
            carrier["traceparent"] = parent
        reference = carrier.get("traceparent", "")
        if not reference and self.identity == "noa-caller":
            # The ingress has no Observe activity and no CE content rule applies to it, so its
            # reference is a fresh pair, like the Envoy filter's for routes without a body carrier.
            reference = f"00-{os.urandom(16).hex()}-{os.urandom(8).hex()}-01"
        match = re.fullmatch(r"00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}", reference)
        if not match or not any(c != "0" for c in match.group(1)) or not any(c != "0" for c in match.group(2)):
            raise RuntimeError("Observe activity context unavailable; request not sent")
        return reference


def publish_send(sender, target, tool_input, *, message_input, call_id):
    """Instrument the custom SHADi boundary like the SDK's A2A client: emit `a2a.message.sent` and, as its
    child, the pre-call `tool.started` that holds the text. Returns the ID of the `a2a.message.sent` event,
    the same `event.id` the SDK writes into the carrier that Envoy reads. `message_input` is the A2A message
    as JSON, like the SDK's `message.input`: a CE reads the parts of that object, not a bare string."""
    from opentelemetry import trace
    from opentelemetry.context import get_value
    session_id = get_value("session.id")
    if not isinstance(session_id, str) or not session_id or not trace.get_current_span().get_span_context().is_valid:
        return None
    from ioa_observe.sdk.tracing.runtime_event_emitter import emit_runtime_event
    from ioa_observe.sdk.tracing.runtime_events import RuntimeEventAttribute, RuntimeEventName, build_runtime_event_attributes
    from ioa_observe.sdk.tracing.topology import emit_topology_event, next_session_event_version
    sent = emit_topology_event(
        RuntimeEventName.A2A_MESSAGE_SENT.value, session_id=session_id, include_snapshot=True,
        source=sender, target=target, operation="send_message", message_id=call_id, protocol="a2a",
        message_input=message_input,
    )
    event_id = sent.get("event.id") if sent else None
    if not isinstance(event_id, str) or not event_id:
        raise RuntimeError("Observe message event unavailable; request not sent")
    emit_runtime_event(build_runtime_event_attributes(
        RuntimeEventName.TOOL_STARTED, session_id=session_id,
        snapshot_version=next_session_event_version(session_id),
        **{"tool.name": f"a2a_message:{target}", "tool.input": tool_input, "tool.call.id": call_id,
           RuntimeEventAttribute.EVENT_PARENT_ID.value: event_id},
    ))
    return event_id
