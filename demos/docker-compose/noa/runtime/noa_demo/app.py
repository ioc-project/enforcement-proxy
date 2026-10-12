"""Compose upstream business logic with governed HTTP transports."""
import os
from contextlib import asynccontextmanager

import httpx
from fastapi import FastAPI, Request, HTTPException
from fastapi.responses import Response
import uvicorn

from a2a.client import ClientConfig, ClientFactory
from a2a.utils.constants import TransportProtocol
from a2a.helpers import new_text_message, get_stream_response_text
from a2a.types.a2a_pb2 import Role, SendMessageRequest, AgentInterface
from a2a.server.request_handlers import DefaultRequestHandler
from a2a.server.tasks import InMemoryTaskStore
from a2a.server.routes import create_rest_routes, add_a2a_routes_to_fastapi
from fastmcp import Client as McpClient
from fastmcp.client.transports import StreamableHttpTransport
from ioa_observe.sdk.decorators import task
from langchain_openai import ChatOpenAI
from opentelemetry.propagate import inject

from noa_trip_planner.a2a.cards import create_agent_cards
from noa_trip_planner.a2a.executor import SpecialistAgentExecutor
from noa_trip_planner.application_runtime import ApplicationRuntime
from noa_trip_planner.observability import initialize_observe, COORDINATOR_APPLICATION_ID
from noa_trip_planner.tooling.provider import McpToolProvider
from noa_demo.transport import Governance, EnforcementDenied, SPECIALISTS, DecisionBudget, DECISION_DEADLINE_HEADER


def http_cards():
    cards = create_agent_cards("agntcy", "noa-trip-planner-a2a")
    for name, card in cards.items():
        del card.supported_interfaces[:]
        card.supported_interfaces.append(AgentInterface(url=f"https://envoy:8443/a2a/{name}",
            protocol_binding=TransportProtocol.HTTP_JSON, protocol_version="1.0"))
    return cards


def count_executions(app, paths):
    """Independent demo-only evidence at the real destination, not proxy claims."""
    app.state.execution_count = 0
    @app.middleware("http")
    async def count(request, call_next):
        if request.method == "POST" and request.url.path in paths:
            app.state.execution_count += 1
        return await call_next(request)
    @app.get("/execution-count")
    def execution_count():
        return {"count": app.state.execution_count}


class HttpMessenger:
    def __init__(self, governance, http_client=None):
        self.client = http_client or governance.client(event_hooks={
            "request": [governance.prepare_a2a], "response": [governance.check_response]})
        self.factory = ClientFactory(ClientConfig(streaming=False, httpx_client=self.client,
            supported_protocol_bindings=[TransportProtocol.HTTP_JSON]))
        self.cards = http_cards()

    @task(name="a2a_http_send", description="Delegate via governed A2A HTTP", protocol="A2A",
          application_id=COORDINATOR_APPLICATION_ID)
    async def send(self, agent_name, message):
        if agent_name not in SPECIALISTS:
            raise ValueError("Unknown specialist")
        msg = new_text_message(message, role=Role.ROLE_USER)
        carrier = {}
        inject(carrier)
        msg.metadata.update(carrier)
        latest = ""
        async for response in self.factory.create(self.cards[agent_name]).send_message(
                SendMessageRequest(message=msg)):
            text = get_stream_response_text(response).strip()
            if text:
                latest = text
        if not latest:
            raise RuntimeError("Specialist returned no text")
        return latest

    async def close(self):
        await self.client.aclose()


class ModeratorRuntime:
    """The upstream API accepts a runtime instance; no upstream API patch required."""
    messenger = None

    @property
    def ready(self):
        return self.messenger is not None

    async def start(self):
        initialize_observe(COORDINATOR_APPLICATION_ID)
        self.messenger = HttpMessenger(Governance("noa-moderator"))

    async def stop(self):
        if self.messenger:
            await self.messenger.close()
        self.messenger = None

    def require_messenger(self):
        if not self.messenger:
            raise RuntimeError("Moderator not ready")
        return self.messenger


def wire_llm(governance):
    """Only the client transport changes; prompts, tools and agent loops stay upstream."""
    from noa_trip_planner.agents import base_agent, moderator_agent
    client = governance.client(event_hooks={"request": [governance.prepare_llm],
        "response": [governance.check_response]})
    def governed_model(**kwargs):
        return ChatOpenAI(**kwargs, http_async_client=client, max_retries=0)
    base_agent.ChatOpenAI = governed_model
    moderator_agent.ChatOpenAI = governed_model
    return client


def specialist_app(name, governance):
    @asynccontextmanager
    async def lifespan(app):
        initialize_observe(COORDINATOR_APPLICATION_ID)
        llm_client = wire_llm(governance)
        target = McpClient(StreamableHttpTransport(f"https://envoy:8443/mcp/{name}",
            httpx_client_factory=governance.mcp_client_factory))
        provider = McpToolProvider(target)
        await provider.start()
        agents = ApplicationRuntime._create_specialists(provider)
        handler = DefaultRequestHandler(agent_executor=SpecialistAgentExecutor(agents[name]),
            task_store=InMemoryTaskStore(), agent_card=http_cards()[name])
        add_a2a_routes_to_fastapi(app, rest_routes=create_rest_routes(handler))
        app.state.ready = True
        try:
            yield
        finally:
            app.state.ready = False
            await llm_client.aclose()
    app = FastAPI(lifespan=lifespan)
    count_executions(app, {"/message:send", "/message:stream"})
    @app.get("/ready")
    def ready():
        if not getattr(app.state, "ready", False):
            raise HTTPException(503, "Specialist not ready")
        return {"status": "ready"}
    return app


def ingress_app(governance):
    @asynccontextmanager
    async def lifespan(app):
        initialize_observe(COORDINATOR_APPLICATION_ID)
        yield
    app = FastAPI(lifespan=lifespan)
    @app.post("/ask")
    async def ask(request: Request):
        body = await request.body()
        try:
            budget = DecisionBudget.start()
            parent = await governance.publish("noa-planner", body, path="/ingress/ask",
                parent=request.headers.get("traceparent", ""), budget=budget)
            budget.remaining()
            async with governance.client() as client:
                response = await client.post("https://envoy:8443/ingress/ask", content=body,
                    headers={"content-type": "application/json", "traceparent": parent,
                        DECISION_DEADLINE_HEADER: str(budget.deadline_ms)})
            return Response(content=response.content, status_code=response.status_code,
                media_type=response.headers.get("content-type", "application/json"))
        except (ValueError, UnicodeDecodeError):
            raise HTTPException(400, "Invalid or oversized JSON request")
        except (RuntimeError, OSError, httpx.HTTPError):
            raise HTTPException(503, "Enforcement context unavailable; request not sent")
    @app.get("/ready")
    @app.get("/health")
    async def ready():
        async with governance.client() as client:
            response = await client.get("https://envoy:8443/readiness")
        if response.status_code != 200:
            raise HTTPException(503, "Moderator not ready")
        return {"status": "ready"}
    @app.get("/version")
    def version():
        from importlib.metadata import version
        return {"version": version("noa-trip-planner-a2a")}
    return app


def main():
    role = os.environ["NOA_ROLE"]
    identity = "noa-caller" if role == "ingress" else "noa-" + role.replace("_", "-")
    governance = Governance(identity)
    if role == "ingress":
        app = ingress_app(governance)
    elif role == "moderator":
        wire_llm(governance)
        from noa_trip_planner.api import create_app
        app = create_app(ModeratorRuntime())
        count_executions(app, {"/ask"})
    elif role in SPECIALISTS:
        app = specialist_app(role, governance)
    else:
        raise ValueError("Unsupported NOA role")
    uvicorn.run(app, host="0.0.0.0", port=8000)


if __name__ == "__main__":
    main()
