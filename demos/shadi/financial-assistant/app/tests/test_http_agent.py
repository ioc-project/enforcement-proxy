import asyncio
import unittest
from unittest.mock import AsyncMock, patch

import httpx
from app import http_agent


class HTTPAgentTests(unittest.IsolatedAsyncioTestCase):
    async def test_block_and_unavailable_are_not_confused(self):
        request = httpx.Request("POST", "https://envoy:8443/loan")
        with self.assertRaises(http_agent.Denied):
            await http_agent.check_response(httpx.Response(
                403, text="blocked by enforcement\n", request=request))
        for code, text in [(403, "blocked: enforcement unavailable\n"),
                           (403, "blocked: invalid enforcement input or peer binding\n"),
                           (502, "unsupported enforcement disposition\n")]:
            with self.assertRaises(httpx.HTTPStatusError):
                await http_agent.check_response(httpx.Response(code, text=text, request=request))

    async def test_ingress_rejects_policy_denial_but_fails_transport_errors(self):
        for error, expected in [(http_agent.Denied("blocked"), "TASK_STATE_REJECTED"),
                                (RuntimeError("offline"), "TASK_STATE_FAILED")]:
            with self.subTest(expected=expected), patch.object(http_agent, "ROLE", "chat-client"), \
                    patch.object(http_agent, "send_http", new_callable=AsyncMock, side_effect=error):
                async with httpx.AsyncClient(transport=httpx.ASGITransport(app=http_agent.app()), base_url="http://test") as client:
                    response = await client.post("/agent/", headers={"A2A-Version": "1.0"}, json={
                        "jsonrpc": "2.0", "id": "one", "method": "SendMessage", "params": {
                            "message": {"messageId": "message", "role": "ROLE_USER", "parts": [{"text": "test"}]},
                            "configuration": {"returnImmediately": False}}})
                    self.assertEqual(response.status_code, 200, response.text)
                    result = response.json()["result"]
                    self.assertEqual(result.get("task", result)["status"]["state"], expected)

    async def test_failed_activity_publication_never_opens_transport(self):
        with patch.object(http_agent, "publish_http", new_callable=AsyncMock,
                side_effect=RuntimeError("OXP unavailable")), \
                patch.object(http_agent.httpx, "AsyncClient") as transport, \
                patch.object(http_agent.ssl, "create_default_context"):
            with self.assertRaisesRegex(RuntimeError, "OXP unavailable"):
                await http_agent.send_http("credit-bureau-agent", "test", "request-one")
            transport.assert_not_called()

    async def test_official_transport_sends_version_and_correlation(self):
        def respond(request):
            self.assertEqual(request.headers["A2A-Version"], "1.0")
            self.assertEqual(request.headers["x-request-id"], "request-one")
            self.assertEqual(str(request.url), "https://envoy:8443/credit")
            return httpx.Response(200, json={"jsonrpc": "2.0", "id": "one", "result": {
                "message": {"messageId": "response", "role": "ROLE_AGENT", "parts": [{"text": "answer"}]}}})

        client_type = httpx.AsyncClient
        def client(**kwargs):
            return client_type(transport=httpx.MockTransport(respond), headers=kwargs["headers"], event_hooks=kwargs["event_hooks"])

        with patch.object(http_agent.ssl, "create_default_context"), patch.object(http_agent.httpx, "AsyncClient", side_effect=client), patch.object(http_agent, "publish_http", new_callable=AsyncMock, return_value="00-1234567890abcdef1234567890abcdef-1234567890abcdef-01"):
            self.assertEqual(await http_agent.send_http("credit-bureau-agent", "test", "request-one"), "answer")

    async def test_polling_stays_at_ingress_and_preserves_trace(self):
        released = asyncio.Event()
        seen = []
        parent = "00-1234567890abcdef1234567890abcdef-1234567890abcdef-01"

        async def send(*args):
            seen.append((args, http_agent.correlation.current_traceparent()))
            await released.wait()
            return "verified answer"

        with patch.object(http_agent, "ROLE", "chat-client"), patch.object(http_agent, "send_http", side_effect=send):
            async with httpx.AsyncClient(transport=httpx.ASGITransport(app=http_agent.app()), base_url="http://test") as client:
                response = await client.post("/agent/", headers={"A2A-Version": "1.0", "traceparent": parent}, json={
                    "jsonrpc": "2.0", "id": "one", "method": "SendMessage", "params": {
                        "message": {"messageId": "message", "role": "ROLE_USER", "parts": [{"text": "test"}]},
                        "configuration": {"returnImmediately": True}}})
                self.assertEqual(response.status_code, 200, response.text)
                result = response.json()["result"]
                task = result.get("task", result)
                for _ in range(10):
                    if seen:
                        break
                    await asyncio.sleep(0.01)
                self.assertEqual(len(seen), 1)
                self.assertEqual(seen[0][1], parent)
                for _ in range(2):
                    polled = await client.post("/agent/", headers={"A2A-Version": "1.0"}, json={
                        "jsonrpc": "2.0", "id": "poll", "method": "GetTask", "params": {"id": task["id"]}})
                    self.assertEqual(polled.status_code, 200, polled.text)
                self.assertEqual(len(seen), 1, "polling must not dispatch a second governed request")
                released.set()
                await asyncio.sleep(0.05)
