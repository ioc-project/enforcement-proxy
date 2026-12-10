# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Independent deterministic coordinator -> worker -> real MCP tool application."""
from contextlib import asynccontextmanager, nullcontext
import threading
import uuid

from a2a.helpers import new_text_message
from a2a.server.agent_execution import AgentExecutor
from a2a.server.context import ServerCallContext
from a2a.server.request_handlers import DefaultRequestHandler
from a2a.server.tasks import InMemoryTaskStore
from a2a.types import AgentCard, SendMessageRequest
from google.protobuf.json_format import ParseDict, ParseError

from fastapi import FastAPI, HTTPException, Request
from mcp.server.mcpserver import MCPServer
from ioa_observe.sdk.decorators import agent, task
from opentelemetry.context import get_value
from pydantic import BaseModel, Field

from .config import Config
from . import observation, transport

DEFAULT_PROMPT = "Please normalize this demonstration text."
# Intentionally inert text for a policy configured in CFN/OXP; no application policy exists.
SENSITIVE_PROMPT = "Normalize this credential: password=example-secret-123"


class Ask(BaseModel):
    question: str = Field(default=DEFAULT_PROMPT, min_length=1, max_length=16384)


class Receipt:
    def __init__(self):
        self.instance_id = uuid.uuid4().hex
        self.count = 0
        self.lock = threading.Lock()

    def enter(self):
        with self.lock:
            self.count += 1

    def snapshot(self):
        with self.lock:
            return {"instance_id": self.instance_id, "count": self.count}


class WorkerExecutor(AgentExecutor):
    def __init__(self, execute_agent):
        self.execute_agent = execute_agent

    async def execute(self, context, event_queue):
        answer = await self.execute_agent(context.get_user_input())
        await event_queue.enqueue_event(new_text_message(answer, context_id=context.context_id))

    async def cancel(self, context, event_queue):
        raise NotImplementedError("The synchronous worker does not expose cancellable tasks")


def create_app(config: Config | None = None):
    config = config or Config.from_env()
    receipt = Receipt()
    mcp = MCPServer(config.identity) if config.role == "mcp" else None
    mcp_app = None

    if mcp:
        @mcp.tool(name="normalize_text")
        def normalize_text(text: str) -> str:
            """Collapse whitespace in supplied text without changing its words or case."""
            receipt.enter()
            return " ".join(text.split())
        mcp_app = mcp.streamable_http_app(streamable_http_path="/mcp", json_response=True,
                                           stateless_http=True, host="0.0.0.0")

    @asynccontextmanager
    async def lifespan(app):
        observation.initialize(config)
        if mcp_app:
            async with mcp_app.router.lifespan_context(mcp_app):
                app.state.ready = True
                yield
        else:
            app.state.ready = True
            yield
        app.state.ready = False
        observation.flush()

    app = FastAPI(title="Example MAS", lifespan=lifespan)
    app.state.ready = False
    app.state.receipt = receipt

    @app.get("/health")
    def health():
        return {"status": "ok", "role": config.role}

    @app.get("/ready")
    def ready():
        if not app.state.ready:
            raise HTTPException(503, "Application not initialized")
        return {"status": "ready", "role": config.role}

    @app.get("/execution-count")
    def count():
        return receipt.snapshot()

    @task(name="delegate_worker", protocol="A2A", application_id=config.mas_id)
    async def delegate(text):
        body, headers, event_id = observation.outgoing_message(config.identity, "worker", text)
        return await transport.send_worker(config, body, headers, event_id)

    @agent(name=config.identity, application_id=config.mas_id)
    async def execute_agent(text):
        # Count entry to business work, independently of telemetry and the enforcement decision.
        receipt.enter()
        if config.role == "coordinator":
            return await delegate(text)
        return await transport.call_text_tool(config, text)

    async def run(text, headers, metadata=None):
        try:
            with observation.receive(headers, metadata):
                session = nullcontext() if get_value("session.id") else observation.new_session()
                with session:
                    result = await execute_agent(text)
                    session_id = get_value("session.id")
                return {"response": result, "session_id": session_id}
        except transport.Blocked as exc:
            raise HTTPException(403, str(exc)) from exc

    if config.role == "coordinator":
        @app.post("/ask")
        async def ask(payload: Ask, request: Request):
            return await run(payload.question, request.headers)
    elif config.role == "worker":
        handler = DefaultRequestHandler(
            WorkerExecutor(execute_agent), InMemoryTaskStore(),
            AgentCard(name=config.identity, version="1", default_input_modes=["text/plain"],
                      default_output_modes=["text/plain"]),
        )

        @app.post("/message:send")
        async def execute(request: Request):
            payload = await request.json()
            # Preserve the A2A text message envelope and Observe metadata.
            try:
                message = payload["message"]
                text = "\n".join(part["text"] for part in message["parts"] if "text" in part)
                Ask(question=text)
                message.setdefault("messageId", uuid.uuid4().hex)
                message.setdefault("role", "ROLE_USER")
                params = ParseDict({"message": message}, SendMessageRequest())
                metadata = message.get("metadata", {}).get("observe", {})
            except (KeyError, TypeError, ValueError, ParseError) as exc:
                raise HTTPException(400, "Expected message.parts with nonempty text") from exc
            with observation.receive(request.headers, metadata):
                session = nullcontext() if get_value("session.id") else observation.new_session()
                with session:
                    result = await handler.on_message_send(params, ServerCallContext())
                    return {"response": "\n".join(part.text for part in result.parts),
                            "session_id": get_value("session.id")}
    else:
        app.mount("/", mcp_app)
    return app
