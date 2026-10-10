"""Publication must precede forwarding, with no direct-upstream fallback."""
import json
import unittest
from unittest.mock import AsyncMock

import httpx
import httpx2
from noa_demo.transport import Governance, EnforcementDenied


class TransportTest(unittest.IsolatedAsyncioTestCase):
    async def test_all_mcp_operations_use_bound_control_or_tool_routes(self):
        seen = []
        async def upstream(request):
            seen.append((request.method, request.url.path, request.headers["traceparent"]))
            return httpx2.Response(200, json={})
        governance = Governance("noa-schedule-agent", tls=False)
        governance.publish = AsyncMock(return_value="00-" + "1" * 32 + "-" + "2" * 16 + "-01")
        async with httpx2.AsyncClient(transport=httpx2.MockTransport(upstream),
                event_hooks={"request": [governance.prepare_mcp]}) as client:
            for method, body in (("POST", {"method": "initialize"}),
                                 ("POST", {"method": "tools/list"}),
                                 ("POST", {"method": "tools/call", "params": {"name": "read_schedule_document"}}),
                                 ("GET", None), ("DELETE", None)):
                await client.request(method, "https://envoy:8443/mcp/schedule_agent", json=body)
        self.assertEqual([(m, p) for m, p, _ in seen], [
            ("POST", "/mcp-control/schedule_agent"), ("POST", "/mcp-control/schedule_agent"),
            ("POST", "/mcp-call/schedule_agent"), ("GET", "/mcp-control/schedule_agent"),
            ("DELETE", "/mcp-control/schedule_agent")])
        self.assertEqual(governance.publish.await_count, 5)
        self.assertTrue(all(tp.endswith("-" + "2" * 16 + "-01") for _, _, tp in seen))

    async def test_publication_failure_prevents_llm_request(self):
        sent = []
        async def upstream(request):
            sent.append(request)
            return httpx.Response(200)
        governance = Governance("noa-moderator", tls=False)
        governance.publish = AsyncMock(side_effect=RuntimeError("OXP unavailable"))
        async with httpx.AsyncClient(transport=httpx.MockTransport(upstream),
                event_hooks={"request": [governance.prepare_llm]}) as client:
            with self.assertRaisesRegex(RuntimeError, "OXP unavailable"):
                await client.post("https://envoy:8443/llm/moderator/v1/chat/completions", json={"messages": []})
        self.assertEqual(sent, [])

    async def test_denial_is_explicit_and_not_retried_as_success(self):
        request = httpx.Request("POST", "https://envoy:8443/ingress/ask")
        with self.assertRaises(EnforcementDenied):
            await Governance.check_response(httpx.Response(403, text="blocked", request=request))

    async def test_mcp_wrong_identity_and_non_json_fail_before_send(self):
        governance = Governance("noa-schedule-agent", tls=False)
        governance.publish = AsyncMock()
        for path, body in (("/mcp/concierge_agent", b'{}'), ("/mcp/schedule_agent", b'invalid')):
            with self.subTest(path=path), self.assertRaises(ValueError):
                await governance.prepare_mcp(httpx2.Request("POST", "https://envoy:8443" + path, content=body))
        governance.publish.assert_not_awaited()
