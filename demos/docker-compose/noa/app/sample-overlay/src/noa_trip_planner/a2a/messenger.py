"""Coordinator messaging adapters for delegated A2A requests."""

from collections.abc import Awaitable, Callable, Mapping
from typing import Protocol

import httpx
import slim_bindings
from a2a.helpers import get_stream_response_text, new_text_message
from a2a.types.a2a_pb2 import AgentCard, Role, SendMessageRequest
from ioa_observe.sdk.decorators import task as ioa_observe_task
from opentelemetry.propagate import inject
from slima2a.client_transport import (
    ClientConfig,
    MultiAgentClientFactory,
    SRPCTransport,
    slimrpc_channel_factory,
)

from noa_trip_planner.observability import COORDINATOR_APPLICATION_ID
from noa_trip_planner.a2a import host_ipc
from noa_trip_planner.enforcement import held_message
from noa_trip_planner.call_events import agent_call


class ContextualSRPCTransport(SRPCTransport):
    """Propagate the message carrier in the SLIMRPC transport envelope."""

    async def send_message(self, request, *, context=None):
        carrier = {key: request.message.metadata[key] for key in ("traceparent", "tracestate") if key in request.message.metadata}
        return await self.stub.SendMessage(request, metadata=carrier)

    async def send_message_streaming(self, request, *, context=None):
        carrier = {key: request.message.metadata[key] for key in ("traceparent", "tracestate") if key in request.message.metadata}
        async for response in self.stub.SendStreamingMessage(request, metadata=carrier):
            yield response


class AgentMessenger(Protocol):
    """Delegate one textual task to a named agent."""

    async def send(self, agent_name: str, task: str) -> str: ...


class SlimA2AMessenger:
    """Send formal A2A messages over a shared SLIM runtime connection."""

    def __init__(
        self,
        cards: Mapping[str, AgentCard],
        local_app: slim_bindings.App,
        connection_id: int,
        timeout_seconds: float = 120,
        publisher=None,
        sender_socket="/run/sender/send.sock",
        publishers=None,
    ):
        self._cards = cards
        self._publisher = publisher
        self._publishers = publishers or {}
        self._sender_socket = sender_socket
        self._httpx_client = httpx.AsyncClient(timeout=timeout_seconds)
        if self._publishers and set(cards) <= set(self._publishers):
            self._factory = None
            return
        config = ClientConfig(
            supported_protocol_bindings=["slimrpc"],
            streaming=publisher is None,
            httpx_client=self._httpx_client,
            slimrpc_channel_factory=slimrpc_channel_factory(local_app, connection_id),
        )
        self._factory = MultiAgentClientFactory(config)
        self._factory.register("slimrpc", ContextualSRPCTransport.create)

    async def send(self, agent_name: str, task: str) -> str:
        with agent_call("noa-" + agent_name.replace("_", "-")):
            return await self._send(agent_name, task)

    @ioa_observe_task(
        name="a2a_slimrpc_send",
        description="Send an A2A request over SLIMRPC",
        protocol="A2A",
        application_id=COORDINATOR_APPLICATION_ID,
    )
    async def _send(self, agent_name: str, task: str) -> str:
        card = self._cards.get(agent_name)
        if card is None:
            raise ValueError(f"Unknown A2A agent: {agent_name}")

        message = new_text_message(task, role=Role.ROLE_USER)
        trace_context: dict[str, str] = {}
        inject(trace_context)
        message.metadata.update(trace_context)
        publisher = self._publishers.get(agent_name)
        if publisher is None and agent_name == "schedule_agent":
            publisher = self._publisher
        if publisher is not None:
            activity = await publisher.publish(message, task)
            destination = "noa-" + agent_name.replace("_", "-")
            return await host_ipc.send(self._sender_socket, destination, held_message(message), activity)
        if self._factory is None:
            raise RuntimeError("No registered protected specialist route")
        client = self._factory.create(card=card)
        request = SendMessageRequest(message=message)
        latest_text = ""
        async for response in client.send_message(request=request):
            if "TASK_STATE_FAILED" in str(response):
                raise RuntimeError("Delegation denied or unavailable: " + str(response))
            response_text = get_stream_response_text(response).strip()
            if response_text:
                latest_text = response_text
        if not latest_text:
            raise RuntimeError(f"A2A agent returned no text: {agent_name}")
        return latest_text

    async def close(self) -> None:
        await self._httpx_client.aclose()
        if self._publisher is not None:
            await self._publisher.close()
        for publisher in self._publishers.values():
            await publisher.close()


class InMemoryAgentMessenger:
    """Explicit development adapter that dispatches without a transport."""

    def __init__(self, handlers: Mapping[str, Callable[[str], Awaitable[str]]]):
        self._handlers = handlers

    async def send(self, agent_name: str, task: str) -> str:
        handler = self._handlers.get(agent_name)
        if handler is None:
            raise ValueError(f"Unknown in-memory agent: {agent_name}")
        return await handler(task)
