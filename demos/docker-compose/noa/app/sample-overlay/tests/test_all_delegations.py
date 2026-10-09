"""Every Envoy specialist delegation crosses the protected socket."""
from unittest.mock import AsyncMock

import pytest
from a2a.types.a2a_pb2 import AgentCard
from noa_trip_planner.a2a import messenger


@pytest.mark.asyncio
@pytest.mark.parametrize("agent", ["schedule_agent", "itinerary_agent", "concierge_agent"])
async def test_all_registered_specialists_use_published_private_dispatch(monkeypatch, agent):
    client = object.__new__(messenger.SlimA2AMessenger)
    client._cards = {agent: AgentCard()}
    publisher = AsyncMock()
    publisher.publish.return_value = {"trace_id": "1"*32, "span_id": "2"*16}
    client._publisher = None
    client._publishers = {agent: publisher}
    client._sender_socket = "/run/sender/send.sock"
    dispatch = AsyncMock(return_value="specialist result")
    monkeypatch.setattr(messenger.host_ipc, "send", dispatch)
    result = await client.send(agent, "Find route, schedule or fare")
    assert result == "specialist result"
    args = dispatch.call_args.args
    assert args[0] == "/run/sender/send.sock"
    assert args[1] == "noa-" + agent.replace("_", "-")
    assert args[3] == {"trace_id": "1"*32, "span_id": "2"*16}
    publisher.publish.assert_awaited_once()
