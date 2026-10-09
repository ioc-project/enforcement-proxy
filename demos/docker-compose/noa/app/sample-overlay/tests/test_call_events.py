import httpx
import asyncio
import pytest
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter


@pytest.mark.asyncio
@pytest.mark.parametrize("kind,status,outcome", [("LLM", 200, "COMPLETED"), ("MCP", 403, "BLOCKED")])
async def test_call_events_cover_response_completion_and_denial(kind, status, outcome):
    from noa_trip_planner.call_events import CallTelemetry
    exporter = InMemorySpanExporter()
    telemetry = CallTelemetry("mas", exporter)
    transport = telemetry.wrap_transport(httpx, httpx.MockTransport(lambda r: httpx.Response(status, json={"result": "ok"})),
                                         "noa-schedule-agent", "noa-" + kind.lower(), kind)
    async with httpx.AsyncClient(transport=transport) as client:
        response = await client.post("https://envoy/call", json={"method": "tools/call"})
        assert response.status_code == status
    spans = exporter.get_finished_spans()
    assert len(spans) == 1
    assert [e.name for e in spans[0].events] == [kind + "CallStart", kind + "CallEnd"]
    assert spans[0].events[-1].attributes["demo.call.outcome"] == outcome
    assert spans[0].attributes["demo.source_agent_id"] == "noa-schedule-agent"
    assert "result" not in str(spans[0].attributes)
    await telemetry.close()


@pytest.mark.asyncio
async def test_agent_error_exports_paired_events_without_exception_secret():
    from noa_trip_planner.call_events import CallTelemetry
    exporter = InMemorySpanExporter()
    telemetry = CallTelemetry("mas", exporter)
    with pytest.raises(RuntimeError):
        with telemetry.call("Agent", "noa-moderator", "noa-schedule-agent"):
            raise RuntimeError("secret-token-and-user-prompt")
    span = exporter.get_finished_spans()[0]
    assert [e.name for e in span.events] == ["AgentCallStart", "AgentCallEnd"]
    assert span.events[-1].attributes["demo.call.outcome"] == "ERROR"
    assert "secret-token" not in str(span.events)
    await telemetry.close()


@pytest.mark.asyncio
async def test_publication_failure_exports_end_and_never_sends():
    from noa_trip_planner.call_events import CallTelemetry
    exporter = InMemorySpanExporter()
    telemetry = CallTelemetry("mas", exporter)
    requests = []
    class Gate:
        async def before_request(self, request):
            raise RuntimeError("OXP unavailable")
    transport = telemetry.wrap_transport(httpx, httpx.MockTransport(lambda r: requests.append(r)),
                                         "noa-moderator", "noa-llm", "LLM", Gate())
    async with httpx.AsyncClient(transport=transport) as client:
        with pytest.raises(RuntimeError):
            await client.post("https://envoy/call", json={"messages": []})
    assert requests == []
    assert [e.name for e in exporter.get_finished_spans()[0].events] == ["LLMCallStart", "LLMCallEnd"]
    await telemetry.close()


@pytest.mark.asyncio
async def test_stream_end_waits_for_body_and_cancellation_is_reported():
    from noa_trip_planner.call_events import CallTelemetry
    exporter = InMemorySpanExporter()
    telemetry = CallTelemetry("mas", exporter)
    started = asyncio.Event()
    class StreamingBody(httpx.AsyncByteStream):
        async def __aiter__(self):
            yield b"data: first\n\n"
            started.set()
            await asyncio.Event().wait()
    transport = telemetry.wrap_transport(httpx,
        httpx.MockTransport(lambda r: httpx.Response(200, stream=StreamingBody())),
        "noa-moderator", "noa-llm", "LLM")
    async with httpx.AsyncClient(transport=transport) as client:
        async with client.stream("POST", "https://envoy/call", json={"messages": []}) as response:
            assert not exporter.get_finished_spans(), "headers are not call completion"
            reading = asyncio.create_task(response.aread())
            await started.wait()
            reading.cancel()
            with pytest.raises(asyncio.CancelledError):
                await reading
    span = exporter.get_finished_spans()[0]
    assert [e.name for e in span.events] == ["LLMCallStart", "LLMCallEnd"]
    assert span.events[-1].attributes["demo.call.outcome"] == "CANCELLED"
    assert len(exporter.get_finished_spans()) == 1
    await telemetry.close()
