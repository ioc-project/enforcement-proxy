# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Real AGNTCY Observe SDK lifecycle and custom HTTP A2A transport instrumentation.

The SDK emits events and exports to OXP. It performs no policy decisions.
The HTTP transport uses the same SDK event APIs as NOA's custom SHADi sender.
"""
import json
import uuid
from contextlib import contextmanager

from ioa_observe.sdk import Observe
from ioa_observe.sdk.instruments import Instruments
from ioa_observe.sdk.instrumentations.mcp import McpInstrumentor
from ioa_observe.sdk.tracing import session_start, set_session_id
from ioa_observe.sdk.tracing.pre_call_events import emit_tool_started_before_send
from ioa_observe.sdk.tracing.topology import emit_topology_event
from opentelemetry.context import attach, detach, get_value
from opentelemetry.propagate import extract, inject
from opentelemetry import trace

from .observe_socket import socket_exporters


def initialize(config):
    with socket_exporters(config.otlp_endpoint):
        Observe.init(config.mas_id, api_endpoint=config.otlp_endpoint,
                     instruments={Instruments.REQUESTS, Instruments.URLLIB3},
                     resource_attributes={"mas.id": config.mas_id, "workspace": config.workspace,
                                          "agent.id" if config.role != "mcp" else "mcp.server.id": config.identity})
    instrumentor = McpInstrumentor()
    if not instrumentor.is_instrumented_by_opentelemetry:
        instrumentor.instrument()


@contextmanager
def receive(headers, metadata=None):
    """Restore real W3C context and the SDK session; detach after each request."""
    token = attach(extract(dict(headers)))
    try:
        metadata = metadata or {}
        session_id = metadata.get("session_id")
        if session_id:
            set_session_id(session_id, traceparent=dict(headers).get("traceparent"))
        yield
    finally:
        detach(token)


def new_session():
    return session_start()


def outgoing_message(identity, target, text):
    """Publish the SDK's pre-call event before a real custom A2A HTTP/IPC send."""
    session_id = get_value("session.id")
    if not session_id or not trace.get_current_span().get_span_context().is_valid:
        raise RuntimeError("Observe session/activity unavailable")
    message = {"messageId": uuid.uuid4().hex, "role": "ROLE_USER", "parts": [{"text": text}]}
    sent = emit_topology_event("a2a.message.sent", session_id=session_id, include_snapshot=True,
                               source=identity, target=target, operation="send_message",
                               message_id=message["messageId"], protocol="a2a",
                               message_input=json.dumps(message, sort_keys=True))
    if not sent or not sent.get("event.id"):
        raise RuntimeError("Observe pre-call event unavailable")
    emit_tool_started_before_send(session_id, f"a2a_message:{target}", text,
                                  call_id=message["messageId"], agent_name=identity,
                                  parent_event_id=sent["event.id"])
    headers = {}
    inject(headers)
    metadata = {"session_id": session_id, "event.id": sent["event.id"],
                "source_agent": identity, "target_agent": target, **headers}
    message["metadata"] = {"observe": metadata}
    return {"message": message}, headers, sent["event.id"]


def flush():
    from opentelemetry._logs import get_logger_provider
    logger_provider = get_logger_provider()
    if hasattr(logger_provider, "force_flush"):
        logger_provider.force_flush(timeout_millis=5000)
    provider = trace.get_tracer_provider()
    if hasattr(provider, "force_flush"):
        provider.force_flush(timeout_millis=5000)
