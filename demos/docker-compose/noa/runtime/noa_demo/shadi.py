"""A2A-only sender authorization through existing trusted SHADi hosts."""
import asyncio
from contextlib import asynccontextmanager
import json
import os

from fastapi import FastAPI, HTTPException, Request
from fastapi.encoders import jsonable_encoder
import httpx
import uvicorn
from ioa_observe.sdk.decorators import task
from opentelemetry.context import attach, detach, get_value, set_value
from opentelemetry.propagate import extract
from google.protobuf.json_format import MessageToDict
from a2a.helpers import new_text_message
from a2a.types.a2a_pb2 import Role, SendMessageRequest

from noa_demo.shadi_evidence import Governance, EnforcementDenied, SPECIALISTS, DecisionBudget
from noa_trip_planner.application_runtime import ApplicationRuntime
from noa_trip_planner.tooling.provider import McpToolProvider
from noa_trip_planner.a2a.executor import SpecialistAgentExecutor
from noa_trip_planner.observability import initialize_observe, COORDINATOR_APPLICATION_ID
from noa_trip_planner.pre_call_events import pre_call_events_enabled, publish_tool_started, span_from_ids


def publish_message_before_send(destination, body, trace_id, span_id):
    """Publish the A2A text as an Observe event before the frame leaves, tied to the span that is submitted.

    This is the same pre-call event the HTTP A2A client publishes (ADR 0042), so the content rules read both
    transports the same way. Nothing is published without a session or when the application has it off."""
    session_id = get_value("session.id")
    if not pre_call_events_enabled() or not isinstance(session_id, str) or not session_id:
        return
    try:
        parts = json.loads(body)["message"]["parts"]
    except (KeyError, TypeError, ValueError):
        return
    text = "\n".join(part["text"] for part in parts if isinstance(part, dict) and isinstance(part.get("text"), str))
    target = destination.removeprefix("noa-").replace("-", "_")
    publish_tool_started(session_id, span_from_ids(trace_id, span_id), f"a2a_message:{target}", json.dumps({"text": text}))


async def dispatch(governance, socket, destination, body, parent=""):
    budget = DecisionBudget.start()
    reference = await governance.reference(destination, body, parent=parent, budget=budget)
    budget.remaining()
    _, trace_id, span_id, _ = reference.split("-")
    publish_message_before_send(destination, body, trace_id, span_id)
    request = {"destination": destination, "body": body.decode(),
        "activity": {"trace_id": trace_id, "span_id": span_id},
        "decision_deadline_ms": budget.deadline_ms}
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


class ShadiMessenger:
    def __init__(self, governance, socket="/run/host/send.sock"):
        self.governance, self.socket = governance, socket

    @task(name="a2a_shadi_send", description="Delegate through trusted SHADi sender", protocol="A2A",
          application_id=COORDINATOR_APPLICATION_ID)
    async def send(self, name, text):
        if name not in SPECIALISTS:
            raise ValueError("Unknown SHADi specialist")
        request = SendMessageRequest(message=new_text_message(text, role=Role.ROLE_USER))
        session_id = get_value("session.id")
        if isinstance(session_id, str) and session_id:
            request.message.metadata.update({"observe": {"session.id": session_id}})
        body = json.dumps(MessageToDict(request)).encode()
        return await asyncio.wait_for(dispatch(self.governance, self.socket,
            "noa-" + name.replace("_", "-"), body), timeout=180)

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
        return {"count": app.state.execution_count}
    return app


def specialist_app(name):
    @asynccontextmanager
    async def lifespan(app):
        initialize_observe(COORDINATOR_APPLICATION_ID)
        provider = McpToolProvider(os.environ["MCP_SERVER_URL"])
        await provider.start()
        agent = ApplicationRuntime._create_specialists(provider)[name]
        app.state.executor = SpecialistAgentExecutor(agent)
        yield
    app = FastAPI(lifespan=lifespan)
    app.state.execution_count = 0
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
        return {"count": app.state.execution_count}
    return app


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
            result = await asyncio.wait_for(dispatch(governance, "/run/host/send.sock", "noa-planner",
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
        async with httpx.AsyncClient(timeout=3, trust_env=False) as client:
            response = await client.get("http://noa-moderator:8000/ready")
        response.raise_for_status()
        return {"status": "ready"}
    return app


def main():
    role = os.environ["NOA_ROLE"]
    app = ingress_app() if role == "ingress" else moderator_app() if role == "moderator" else specialist_app(role)
    uvicorn.run(app, host="0.0.0.0", port=8000)


if __name__ == "__main__":
    main()
