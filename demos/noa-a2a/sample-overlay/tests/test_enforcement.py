import hashlib
import json
from unittest.mock import AsyncMock

import pytest
from a2a.helpers import new_text_message
from a2a.types.a2a_pb2 import Role
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter
import noa_trip_planner.enforcement as enforcement


@pytest.mark.asyncio
@pytest.mark.parametrize("parent", [None, "00-0123456789abcdef0123456789abcdef-1111111111111111-01"])
async def test_proposal_is_child_and_contains_exact_held_message(monkeypatch, parent):
    exporter = InMemorySpanExporter()
    monkeypatch.setattr(enforcement, "OTLPSpanExporter", lambda **kw: exporter)
    client = AsyncMock()
    client.__aenter__.return_value = client
    client.get.return_value.status_code = 200
    monkeypatch.setattr(enforcement.httpx, "AsyncClient", lambda **kw: client)
    publisher = enforcement.ProposalPublisher("http://oxp", "http://otlp", "mas", "source", "noa-schedule-agent")
    message = new_text_message("Schedule <train> & times", role=Role.ROLE_USER)
    if parent:
        message.metadata.update({"traceparent": parent})
    result = await publisher.publish(message, "Schedule <train> & times")
    carrier = message.metadata["traceparent"]
    if parent:
        assert carrier == parent
    activity = exporter.get_finished_spans()[-1]
    assert activity.parent.span_id == int(carrier.split("-")[2], 16)
    assert activity.context.span_id != activity.parent.span_id
    assert result["trace_id"] == carrier.split("-")[1]
    body = enforcement.held_message(message)
    assert activity.attributes["demo.activity.message"] == body
    assert activity.attributes["demo.activity.sha256"] == hashlib.sha256(body.encode()).hexdigest()
    assert json.loads(body)["parts"][0]["text"] == "Schedule <train> & times"
    await publisher.close()


@pytest.mark.asyncio
async def test_invalid_parent_fails_before_export(monkeypatch):
    exporter = InMemorySpanExporter()
    monkeypatch.setattr(enforcement, "OTLPSpanExporter", lambda **kw: exporter)
    publisher = enforcement.ProposalPublisher("http://oxp", "http://otlp", "mas", "source", "dest")
    message = new_text_message("Schedule", role=Role.ROLE_USER)
    message.metadata.update({"traceparent": "00-" + "0"*32 + "-" + "0"*16 + "-01"})
    with pytest.raises(enforcement.ContextUnavailable, match="Invalid parent"):
        await publisher.publish(message, "Schedule")
    assert not exporter.get_finished_spans()
    await publisher.close()
