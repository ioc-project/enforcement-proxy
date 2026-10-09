import asyncio
import json
import struct
from unittest.mock import AsyncMock, Mock

import pytest
from a2a.types.a2a_pb2 import AgentCard

from noa_trip_planner.a2a import host_ipc, messenger


@pytest.mark.asyncio
async def test_sender_route_publishes_then_uses_host_without_direct_slim(monkeypatch):
    publisher = AsyncMock()
    publisher.publish.return_value = {"trace_id":"1"*32,"span_id":"2"*16}
    send = AsyncMock(return_value="schedule")
    monkeypatch.setattr(host_ipc, "send", send)
    instance = messenger.SlimA2AMessenger.__new__(messenger.SlimA2AMessenger)
    instance._cards = {"schedule_agent": AgentCard(name="schedule_agent")}
    instance._publisher = publisher
    instance._publishers = {}
    instance._sender_socket = "/tmp/sender.sock"
    instance._factory = Mock()
    instance._factory.create.side_effect = AssertionError("direct SLIM fallback")
    assert await instance.send("schedule_agent", "morning schedule") == "schedule"
    publisher.publish.assert_awaited_once()
    assert send.await_args.args[0:2] == ("/tmp/sender.sock","noa-schedule-agent")
    publisher.publish.side_effect = RuntimeError("OXP down")
    with pytest.raises(RuntimeError, match="OXP down"):
        await instance.send("schedule_agent", "not sent")
    send.assert_awaited_once()


@pytest.mark.asyncio
async def test_callback_preserves_body_and_propagates_receive_trace(tmp_path):
    seen = []
    async def answer(text):
        from opentelemetry.trace import get_current_span
        seen.append((text, get_current_span().get_span_context().trace_id))
        return "answer"
    path = tmp_path / "execute.sock"
    server = await host_ipc.serve(path, answer)
    try:
        reader, writer = await asyncio.open_unix_connection(path)
        await host_ipc.write_frame(writer, {"body":json.dumps({"parts":[{"text":"morning"}]}),"traceparent":"00-"+"1"*32+"-"+"2"*16+"-01"}, 128*1024)
        assert await host_ipc.read_frame(reader,65536) == {"response":"answer"}
        assert seen == [("morning",int("1"*32,16))]
        writer.close()
        await writer.wait_closed()
        reader, writer = await asyncio.open_unix_connection(path)
        writer.write(struct.pack("!I",2**30))
        await writer.drain()
        assert await host_ipc.read_frame(reader,65536) == {"error":"execution_failed"}
        assert len(seen) == 1
        writer.close()
        await writer.wait_closed()
    finally:
        server.close()
        await server.wait_closed()
