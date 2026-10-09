"""Application lifecycle for MCP-backed specialists and A2A over SLIM."""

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
from noa_trip_planner.a2a import host_ipc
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
from noa_trip_planner.enforcement import ProposalPublisher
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
        self._schedule_server = None
        self._execution_servers = []
        self.tool_providers = {}
        self.agent_executions = {name: 0 for name in ("schedule_agent", "itinerary_agent", "concierge_agent")}

    @property
    def ready(self) -> bool:
        return self.messenger is not None

    async def start(self) -> None:
        if self.settings.a2a_enforce_schedule or self.settings.a2a_enforce_all:
            if self.settings.a2a_transport != "slimrpc":
                raise ValueError("Enforcement requires slimrpc; in-memory delegation bypasses the bridge")
            if not all((self.settings.oxp_api_url, self.settings.oxp_otlp_url, self.settings.mas_id)):
                raise ValueError("Enforcement requires OXP API, OTLP and MAS identity")
        initialize_observe(COORDINATOR_APPLICATION_ID)
        if self.settings.tool_transport == "mcp":
            from noa_trip_planner.http_enforcement import mcp_client
            providers = {}
            for name in self.agent_executions:
                provider = McpToolProvider(mcp_client(name, self.settings.mcp_server_url))
                await provider.start()
                providers[name] = provider
            self.tool_providers = providers
            class ScopedProvider:
                def tools_for(self, name):
                    return providers[name].tools_for(name)
            agents = self._create_specialists(ScopedProvider())
        else:
            if self.settings.a2a_enforce_all:
                raise ValueError("Full enforcement requires remote MCP; local tools bypass Envoy")
            provider = self._create_tool_provider()
            await provider.start()
            agents = self._create_specialists(provider)

        if self.settings.a2a_enforce_all:
            cards = create_agent_cards(self.settings.slim_namespace, self.settings.slim_group)
            publishers = {}
            for name, agent in agents.items():
                def count(name=name):
                    self.agent_executions[name] += 1
                    if name == "schedule_agent": self.schedule_executions += 1
                executor = SpecialistAgentExecutor(agent, on_execute=count)
                path = self.settings.a2a_execution_directory + "/" + name + ".sock"
                self._execution_servers.append(await host_ipc.serve(path, executor.answer))
                publishers[name] = ProposalPublisher(self.settings.oxp_api_url, self.settings.oxp_otlp_url,
                    self.settings.mas_id, "noa-moderator", "noa-" + name.replace("_", "-"))
            messenger = SlimA2AMessenger(cards, None, None,
                timeout_seconds=self.settings.agent_request_timeout_seconds,
                sender_socket=self.settings.a2a_sender_socket, publishers=publishers)
            self._slim_messenger = messenger
            self.messenger = messenger
            return

        if self.settings.a2a_transport == "in_memory":
            self.messenger = InMemoryAgentMessenger(
                {name: self._local_handler(agent) for name, agent in agents.items()}
            )
            return
        if self.settings.a2a_transport != "slimrpc":
            raise ValueError(
                f"Unsupported A2A transport: {self.settings.a2a_transport}"
            )

        cards = create_agent_cards(
            self.settings.slim_namespace,
            self.settings.slim_group,
        )
        def count_schedule():
            self.schedule_executions += 1
        server_cards = create_agent_cards(self.settings.slim_namespace, self.settings.slim_group)
        handlers = {
            name: SRPCHandler(
                server_cards[name],
                DefaultRequestHandler(
                    agent_executor=SpecialistAgentExecutor(agent, on_execute=count_schedule if name == "schedule_agent" else None),
                    task_store=InMemoryTaskStore(),
                    agent_card=server_cards[name],
                ),
            )
            for name, agent in agents.items()
            if name != "schedule_agent" or not self.settings.a2a_enforce_schedule
        }
        if self.settings.a2a_enforce_schedule:
            executor = SpecialistAgentExecutor(agents["schedule_agent"], on_execute=count_schedule)
            self._schedule_server = await host_ipc.serve(self.settings.a2a_schedule_socket, executor.answer)
        runtime = A2ARuntime(self.settings)
        await runtime.start(handlers, client_names=("moderator",))
        messenger = SlimA2AMessenger(
            cards=cards,
            local_app=runtime.apps["moderator"],
            connection_id=runtime.connection_id,
            timeout_seconds=self.settings.agent_request_timeout_seconds,
            publisher=ProposalPublisher(self.settings.oxp_api_url, self.settings.oxp_otlp_url,
                self.settings.mas_id, "noa-moderator",
                "noa-schedule-agent") if self.settings.a2a_enforce_schedule else None,
            sender_socket=self.settings.a2a_sender_socket,
        )
        self._a2a_runtime = runtime
        self._slim_messenger = messenger
        self.messenger = messenger

    async def stop(self) -> None:
        for server in self._execution_servers:
            server.close()
            await server.wait_closed()
        self._execution_servers.clear()
        if self._schedule_server is not None:
            self._schedule_server.close()
            await self._schedule_server.wait_closed()
            self._schedule_server = None
        self.messenger = None
        if self._slim_messenger is not None:
            await self._slim_messenger.close()
        if self._a2a_runtime is not None:
            await self._a2a_runtime.stop()
        self._slim_messenger = None
        self._a2a_runtime = None
        from noa_trip_planner.http_enforcement import close_clients
        from noa_trip_planner.call_events import close
        await close_clients()
        await close()
        self.tool_providers.clear()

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
