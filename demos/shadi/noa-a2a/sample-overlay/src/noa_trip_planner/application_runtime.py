"""Application lifecycle for MCP-backed specialists and A2A over SLIM."""

import asyncio
import os
from pathlib import Path
import httpx
import uvicorn
from fastapi import FastAPI, HTTPException
from opentelemetry.context import attach, detach
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator
from noa_trip_planner.a2a.hosted import HostedScheduleMessenger, PARENT

from a2a.server.request_handlers import DefaultRequestHandler
from a2a.server.tasks import InMemoryTaskStore
from slima2a.handler import SRPCHandler

from noa_trip_planner.a2a.cards import create_agent_cards
from noa_trip_planner.a2a.executor import SpecialistAgentExecutor
from noa_trip_planner.a2a.messenger import (
    AgentMessenger,
    InMemoryAgentMessenger,
    SlimA2AMessenger,
)
from noa_trip_planner.a2a.runtime import A2ARuntime
from noa_trip_planner.agents import ConciergeAgent, ItineraryAgent, ScheduleAgent
from noa_trip_planner.agents.base_agent import SpecializedAgent
from noa_trip_planner.agents.prompts import (
    CONCIERGE_AGENT_PROMPT,
    ITINERARY_AGENT_PROMPT,
    SCHEDULE_AGENT_PROMPT,
)
from noa_trip_planner.observability import (
    COORDINATOR_APPLICATION_ID,
    initialize_observe,
)
from noa_trip_planner.settings import Settings
from noa_trip_planner.tooling.provider import (
    LocalToolProvider,
    McpToolProvider,
    ToolProvider,
)


class ApplicationRuntime:
    """Own transport startup and shutdown for one API process."""

    def __init__(self, settings: Settings):
        self.settings = settings
        self.messenger: AgentMessenger | None = None
        self._a2a_runtime: A2ARuntime | None = None
        self._slim_messenger: SlimA2AMessenger | None = None
        self.schedule_executions = 0
        self._schedule_executor = None
        self._hosted_messenger = None
        self._callback_server = None
        self._callback_task = None

    @property
    def ready(self) -> bool:
        return self.messenger is not None

    async def start(self) -> None:
        if self.settings.a2a_enforce_schedule:
            if self.settings.a2a_transport != "slimrpc":
                raise ValueError("Enforcement requires slimrpc; in-memory delegation bypasses the bridge")
            if not all((self.settings.oxp_api_url, self.settings.oxp_otlp_url, self.settings.mas_id)):
                raise ValueError("Enforcement requires OXP API, OTLP and MAS identity")
        initialize_observe(COORDINATOR_APPLICATION_ID)
        provider = self._create_tool_provider()
        await provider.start()
        agents = self._create_specialists(provider)

        if self.settings.a2a_transport == "in_memory":
            self.messenger = InMemoryAgentMessenger(
                {name: self._local_handler(agent) for name, agent in agents.items()}
            )
            return
        if self.settings.a2a_transport != "slimrpc":
            raise ValueError(
                f"Unsupported A2A transport: {self.settings.a2a_transport}"
            )

        schedule_url = None
        cards = create_agent_cards(
            self.settings.slim_namespace,
            self.settings.slim_group,
            schedule_url=schedule_url,
        )
        def count_schedule():
            self.schedule_executions += 1
        server_cards = create_agent_cards(self.settings.slim_namespace, self.settings.slim_group)
        executors = {name: SpecialistAgentExecutor(agent, on_execute=count_schedule if name == 'schedule_agent' else None)
                     for name, agent in agents.items()}
        self._schedule_executor = executors['schedule_agent']
        handlers = {
            name: SRPCHandler(
                server_cards[name],
                DefaultRequestHandler(
                    agent_executor=executors[name],
                    task_store=InMemoryTaskStore(),
                    agent_card=server_cards[name],
                ),
            )
            for name, agent in agents.items() if not (name == 'schedule_agent' and self.settings.a2a_enforce_schedule)
        }
        runtime = A2ARuntime(self.settings)
        await runtime.start(handlers, client_names=("moderator",))
        messenger = SlimA2AMessenger(
            cards=cards,
            local_app=runtime.apps["moderator"],
            connection_id=runtime.connection_id,
            timeout_seconds=self.settings.agent_request_timeout_seconds,
            publisher=None,
        )
        self._a2a_runtime = runtime
        self._slim_messenger = messenger
        self.messenger = messenger
        if self.settings.a2a_enforce_schedule:
            client = httpx.AsyncClient(transport=httpx.AsyncHTTPTransport(uds=self.settings.hosted_source_socket),
                                      base_url='http://hosted', timeout=self.settings.agent_request_timeout_seconds)
            self._hosted_messenger = HostedScheduleMessenger(messenger, client)
            self.messenger = self._hosted_messenger
            callback = FastAPI()
            @callback.post('/execute')
            async def execute(payload: dict):
                parent = payload.get('traceparent', '')
                task = payload.get('task')
                match = PARENT.fullmatch(parent)
                if not match or not int(match[1], 16) or not int(match[2], 16) or not isinstance(task, str) or not task.strip():
                    raise HTTPException(400, 'Valid activity and task are required')
                token = attach(TraceContextTextMapPropagator().extract({'traceparent': parent}))
                try:
                    return {'result': await self.execute_schedule(task)}
                except Exception as error:
                    raise HTTPException(503, 'Schedule execution failed') from error
                finally:
                    detach(token)
            socket = Path(self.settings.hosted_schedule_socket)
            socket.parent.mkdir(parents=True, exist_ok=True)
            # This private volume belongs only to this trusted NOA process and schedule host.
            socket.unlink(missing_ok=True)
            self._callback_server = uvicorn.Server(uvicorn.Config(callback, uds=str(socket), log_level='warning'))
            self._callback_task = asyncio.create_task(self._callback_server.serve())
            for _ in range(100):
                if self._callback_task.done():
                    await self._callback_task
                    raise RuntimeError('Schedule callback stopped during startup')
                if self._callback_server.started:
                    if os.geteuid() == 0:
                        os.chown(socket, 10003, 10003)
                    socket.chmod(0o660)
                    break
                await asyncio.sleep(.05)
            else:
                raise RuntimeError('Schedule callback did not become ready')

    async def execute_schedule(self, task: str) -> str:
        if self._schedule_executor is None:
            raise RuntimeError('Schedule agent is not ready')
        return await self._schedule_executor.answer(task)

    async def stop(self) -> None:
        self.messenger = None
        if self._callback_server is not None:
            self._callback_server.should_exit = True
            await self._callback_task
            Path(self.settings.hosted_schedule_socket).unlink(missing_ok=True)
        if self._hosted_messenger is not None:
            await self._hosted_messenger.close()
        elif self._slim_messenger is not None:
            await self._slim_messenger.close()
        if self._a2a_runtime is not None:
            await self._a2a_runtime.stop()
        self._slim_messenger = None
        self._a2a_runtime = None

    def require_messenger(self) -> AgentMessenger:
        if self.messenger is None:
            raise RuntimeError("Application runtime is not ready")
        return self.messenger

    def _create_tool_provider(self) -> ToolProvider:
        if self.settings.tool_transport == "mcp":
            return McpToolProvider(self.settings.mcp_server_url)
        if self.settings.tool_transport == "local":
            return LocalToolProvider()
        raise ValueError(f"Unsupported tool transport: {self.settings.tool_transport}")

    @staticmethod
    def _create_specialists(
        provider: ToolProvider,
    ) -> dict[str, SpecializedAgent]:
        return {
            "schedule_agent": ScheduleAgent(
                SCHEDULE_AGENT_PROMPT, provider.tools_for("schedule_agent")
            ),
            "itinerary_agent": ItineraryAgent(
                ITINERARY_AGENT_PROMPT, provider.tools_for("itinerary_agent")
            ),
            "concierge_agent": ConciergeAgent(
                CONCIERGE_AGENT_PROMPT, provider.tools_for("concierge_agent")
            ),
        }

    @staticmethod
    def _local_handler(agent: SpecializedAgent):
        async def handle(task: str) -> str:
            return await agent.answer(task)

        return handle
