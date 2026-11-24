# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""A2A and native MCP sender authorization through trusted hosts."""
import asyncio
from contextlib import asynccontextmanager
import json
import os
import uuid

from fastapi import FastAPI, HTTPException, Request
from fastapi.encoders import jsonable_encoder
import httpx
import uvicorn
from fastmcp import Client
from fastmcp.client.transports import StdioTransport
from ioa_observe.sdk.decorators import task
from opentelemetry import trace
from opentelemetry.context import attach, detach, get_value, set_value
from opentelemetry.propagate import extract
from google.protobuf.json_format import MessageToDict
from a2a.helpers import new_text_message
from a2a.types.a2a_pb2 import Role, SendMessageRequest

from noa_demo.provider import with_model_provider
from noa_demo.shadi_evidence import Governance, EnforcementDenied, SPECIALISTS, DecisionBudget, publish_send
from noa_demo.transport import peer
from noa_trip_planner.application_runtime import ApplicationRuntime
from noa_trip_planner.tooling.provider import McpToolProvider
from noa_trip_planner.a2a.executor import SpecialistAgentExecutor
from noa_trip_planner.observability import initialize_observe as initialize_noa_observe, COORDINATOR_APPLICATION_ID

from noa_demo.observe_socket import socket_exporters


async def dispatch(governance, socket, destination, body, parent="", *, event_id=None):
    budget = DecisionBudget.start()
    reference = await governance.reference(destination, body, parent=parent, budget=budget)
    budget.remaining()
    _, trace_id, span_id, _ = reference.split("-")
    request = {"destination": destination, "body": body.decode(),
        "activity": {"trace_id": trace_id, "span_id": span_id},
        "decision_deadline_ms": budget.deadline_ms}
    # The `a2a.message.sent` event ID, as the SDK's A2A client carries it for Envoy (ADR 0042).
    if event_id:
        request["event_id"] = event_id
    # The Observe session is a pointer the CE uses to read the session from OXP (ADR 0042).
    session_id = get_value("session.id")
    if isinstance(session_id, str) and session_id:
        request["session_id"] = session_id
    frame = json.dumps(request).encode()
    if len(frame) > 128 * 1024:
        raise ValueError("SHADi IPC frame too large")
    reader, writer = await asyncio.wait_for(asyncio.open_unix_connection(socket), budget.remaining())
    try:
        budget.remaining()
        writer.write(len(frame).to_bytes(4, "big") + frame)
        await asyncio.wait_for(writer.drain(), budget.remaining())
        length = int.from_bytes(await reader.readexactly(4), "big")
        if not 0 < length <= 1024 * 1024:
            raise RuntimeError("Invalid SHADi reply frame")
        reply = json.loads(await reader.readexactly(length))
        if reply.get("error") == "blocked":
            raise EnforcementDenied("Call blocked by SHADi sender enforcement")
        if reply.get("error") or not isinstance(reply.get("response"), str):
            raise RuntimeError("SHADi authorization or transport unavailable")
        response = reply["response"]
        if response.startswith("agent error:"):
            raise RuntimeError("Remote specialist failed")
        return response
    finally:
        writer.close()
        await writer.wait_closed()


def initialize_observe(application_id):
    with socket_exporters(os.getenv("OTLP_HTTP_ENDPOINT")):
        return initialize_noa_observe(application_id)


def _activity_traceparent():
    """Legacy reference when no explicit SDK pre-call event is available.

    New sends publish their own tool.started and govern its current task span.
    Older senders retain the delegation tool's parent span as their reference.
    """
    span = trace.get_current_span()
    parent, own = getattr(span, "parent", None), span.get_span_context()
    if parent is None or not parent.is_valid or parent.trace_id != own.trace_id:
        return ""
    return f"00-{parent.trace_id:032x}-{parent.span_id:016x}-{own.trace_flags:02x}"


class ShadiMessenger:
    def __init__(self, governance, socket="/run/host/send.sock"):
        self.governance, self.socket = governance, socket

    @task(name="a2a_shadi_send", description="Delegate through trusted SHADi sender", protocol="A2A",
          application_id=COORDINATOR_APPLICATION_ID)
    async def send(self, name, text):
        if name not in SPECIALISTS:
            raise ValueError("Unknown SHADi specialist")
        destination = peer(name)
        request = SendMessageRequest(message=new_text_message(text, role=Role.ROLE_USER))
        session_id = get_value("session.id")
        if isinstance(session_id, str) and session_id:
            request.message.metadata.update({"observe": {"session.id": session_id}})
        # SDK event publication precedes the decision budget, as in its HTTP A2A instrumentor.
        # The SDK's message.input: the message without the propagation metadata, which changes after emission.
        message = MessageToDict(request.message)
        if isinstance(message.get("metadata"), dict):
            message["metadata"].pop("observe", None)
        event_id = publish_send(self.governance.identity, "noa-" + name.replace("_", "-"), text,
                                message_input=json.dumps(message, sort_keys=True), call_id=request.message.message_id)
        body = json.dumps(MessageToDict(request)).encode()
        return await asyncio.wait_for(dispatch(self.governance, self.socket,
            destination, body, parent="" if event_id else _activity_traceparent(),
            event_id=event_id), timeout=180)

    async def close(self):
        pass


class ShadiRuntime:
    def __init__(self):
        self.messenger = None
        # The upstream API lifecycle registers any native HTTP A2A handlers
        # exposed by its runtime. SHADi supplies its own sender path, so this
        # remains empty while preserving that runtime contract.
        self.http_handlers = {}

    @property
    def ready(self):
        return self.messenger is not None
    async def start(self):
        initialize_observe(COORDINATOR_APPLICATION_ID)
        self.messenger = ShadiMessenger(Governance("noa-moderator", tls=False))
    async def stop(self):
        self.messenger = None
    def require_messenger(self):
        if not self.messenger:
            raise RuntimeError("SHADi moderator not ready")
        return self.messenger


def moderator_app():
    from noa_trip_planner.api import create_app, AskRequest
    from noa_trip_planner.multi_agent_system import ask_question
    app = create_app(ShadiRuntime())
    app.state.execution_count = 0
    app.state.execution_instance_id = uuid.uuid4().hex
    @app.post("/shadi/ask")
    async def ask(payload: AskRequest, request: Request):
        token = attach(extract(dict(request.headers)))
        try:
            app.state.execution_count += 1
            result = await ask_question(payload.question, request.app.state.runtime.require_messenger(),
                payload.thread_id, payload.debugging)
            return {"response": json.dumps(jsonable_encoder(result))}
        finally:
            detach(token)
    @app.get("/execution-count")
    def count():
        return {"instance_id": app.state.execution_instance_id, "count": app.state.execution_count}
    return with_model_provider(app)


def native_mcp_client():
    # The pinned native transport uses the handshake-era MCP wire model.
    return Client(StdioTransport(command="/app/bin/python", args=["-m", "noa_demo.mcp_stdio"],
        env={"PYTHONPATH": "/demo-runtime"}), mode="legacy")


def specialist_app(name):
    @asynccontextmanager
    async def lifespan(app):
        initialize_observe(COORDINATOR_APPLICATION_ID)
        provider = McpToolProvider(native_mcp_client())
        await provider.start()
        agent = ApplicationRuntime._create_specialists(provider)[name]
        app.state.executor = SpecialistAgentExecutor(agent)
        yield
    app = FastAPI(lifespan=lifespan)
    app.state.execution_count = 0
    app.state.execution_instance_id = uuid.uuid4().hex
    @app.post("/shadi/execute")
    async def execute(request: Request):
        payload = await request.json()
        question = "\n".join(p["text"] for p in payload["message"]["parts"] if "text" in p)
        context = extract(dict(request.headers))
        session_id = payload["message"].get("metadata", {}).get("observe", {}).get("session.id")
        if isinstance(session_id, str) and session_id:
            context = set_value("session.id", session_id, context=context)
        token = attach(context)
        try:
            app.state.execution_count += 1
            return {"response": await app.state.executor._run_specialist(question)}
        finally:
            detach(token)
    @app.get("/ready")
    def ready():
        return {"status": "ready"}
    @app.get("/execution-count")
    def count():
        return {"instance_id": app.state.execution_instance_id, "count": app.state.execution_count}
    return with_model_provider(app)


def ingress_app():
    @asynccontextmanager
    async def lifespan(app):
        initialize_observe(COORDINATOR_APPLICATION_ID)
        yield
    app = FastAPI(lifespan=lifespan)
    governance = Governance("noa-caller", tls=False)
    @app.post("/ask")
    async def ask(request: Request):
        try:
            result = await asyncio.wait_for(dispatch(governance, "/run/host/send.sock", peer("planner"),
                await request.body(), request.headers.get("traceparent", "")), timeout=180)
            return json.loads(result)
        except EnforcementDenied:
            raise HTTPException(403, "Blocked by SHADi sender enforcement")
        except (ValueError, UnicodeDecodeError):
            raise HTTPException(400, "Invalid request")
        except (RuntimeError, OSError, asyncio.TimeoutError, asyncio.IncompleteReadError, httpx.HTTPError):
            raise HTTPException(503, "SHADi authorization or execution unavailable")
    @app.get("/ready")
    async def ready():
        # The colocated trusted host has its own transport readiness probe.
        # Direct peer HTTP is outside this application's SHADi boundary.
        return {"status": "ready"}
    return app


def main():
    role = os.environ["NOA_ROLE"]
    app = ingress_app() if role == "ingress" else moderator_app() if role == "moderator" else specialist_app(role)
    uvicorn.run(app, host="0.0.0.0", port=8000)


if __name__ == "__main__":
    main()
