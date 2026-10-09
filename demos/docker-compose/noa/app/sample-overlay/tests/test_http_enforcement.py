"""Catch direct-provider bypass and publication failures before any HTTP send."""
import httpx
import pytest


@pytest.mark.asyncio
@pytest.mark.parametrize("protocol,body,path", [
    ("llm", b'{"messages":[{"role":"user","content":"hello"}]}', "/llm/schedule_agent/v1/chat/completions"),
    ("mcp", b'{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"calculate"}}', "/mcp-call/schedule_agent"),
    ("mcp", b'{"jsonrpc":"2.0","id":1,"method":"initialize"}', "/mcp-control/schedule_agent"),
])
async def test_gate_holds_exact_body_and_binds_fixed_route(protocol, body, path):
    from noa_trip_planner.http_enforcement import RequestGate
    received = []
    class Publisher:
        async def publish_http(self, payload, kind):
            assert payload == body
            assert kind == protocol
            return {"trace_id": "1" * 32, "span_id": "2" * 16}
    def upstream(request):
        received.append(request)
        return httpx.Response(200, json={"ok": True})
    gate = RequestGate("schedule_agent", protocol, Publisher())
    async with httpx.AsyncClient(transport=httpx.MockTransport(upstream), event_hooks={"request": [gate.before_request]}) as client:
        await client.post("https://provider.example/v1/chat/completions", content=body,
                          headers={"authorization": "Bearer secret", "x-api-key": "secret"})
    assert len(received) == 1
    assert str(received[0].url) == "https://envoy:8443" + path
    assert received[0].content == body
    assert "authorization" not in received[0].headers
    assert "x-api-key" not in received[0].headers
    assert received[0].headers["traceparent"] == "00-" + "1" * 32 + "-" + "2" * 16 + "-01"


@pytest.mark.asyncio
async def test_unavailable_activity_never_reaches_upstream():
    from noa_trip_planner.http_enforcement import RequestGate
    class Publisher:
        async def publish_http(self, payload, kind):
            raise RuntimeError("OXP unavailable")
    received = []
    async with httpx.AsyncClient(transport=httpx.MockTransport(lambda req: received.append(req)),
            event_hooks={"request": [RequestGate("moderator", "llm", Publisher()).before_request]}) as client:
        with pytest.raises(RuntimeError, match="OXP unavailable"):
            await client.post("https://provider.example/v1/chat/completions", json={"messages": []})
    assert received == []
