"""Publication must precede forwarding, with no direct-upstream fallback."""
import json
import asyncio
from contextlib import contextmanager
import os
from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import AsyncMock, patch

import httpx
import httpx2
from noa_demo.transport import Governance, EnforcementDenied, DecisionBudget


class TransportTest(unittest.IsolatedAsyncioTestCase):
    async def test_cancelled_publication_never_forwards(self):
        forwarded = []
        exporting = asyncio.Event()
        async def publication(*args, **kwargs):
            exporting.set()
            await asyncio.Event().wait()
        async def upstream(request):
            forwarded.append(request)
            return httpx.Response(200)
        governance = Governance("noa-moderator", tls=False)
        governance.publish = publication
        async with httpx.AsyncClient(transport=httpx.MockTransport(upstream), event_hooks={"request": [governance.prepare_llm]}) as client:
            pending = asyncio.create_task(client.post("https://envoy:8443/llm/moderator/v1/chat/completions", json={}))
            await exporting.wait()
            pending.cancel()
            with self.assertRaises(asyncio.CancelledError):
                await pending
        self.assertEqual(forwarded, [])

    async def test_concurrent_preparations_keep_independent_original_deadlines(self):
        governance = Governance("noa-moderator", tls=False)
        budgets = []
        async def publication(*args, budget, **kwargs):
            budgets.append(budget)
            await asyncio.sleep(0.01)
            return "00-" + "1" * 32 + "-" + "2" * 16 + "-01"
        governance.publish = publication
        requests = [httpx.Request("POST", "https://envoy:8443/llm/moderator/v1/chat/completions", json={}) for _ in range(4)]
        await asyncio.gather(*(governance.prepare_llm(r) for r in requests))
        self.assertEqual(len({id(b) for b in budgets}), 4)
        self.assertEqual([int(r.headers["x-ioc-decision-deadline-ms"]) for r in requests], [b.deadline_ms for b in budgets])

    async def test_duration_units_and_monotonic_clock_prevent_budget_extension(self):
        for value, seconds in (("100ms", 0.1), ("1.5s", 1.5), ("1m2s", 62)):
            with patch.dict(os.environ, {"NOA_DECISION_TIMEOUT": value}), patch("noa_demo.transport.time.time", return_value=1000), patch("noa_demo.transport.time.monotonic", return_value=10):
                budget = DecisionBudget.start()
                self.assertEqual(budget.deadline_ms, int((1000+seconds)*1000))
            with patch("noa_demo.transport.time.time", return_value=999), patch("noa_demo.transport.time.monotonic", return_value=10+seconds+0.01), self.assertRaises(TimeoutError):
                budget.remaining()
        for value in ("0s", "-1s", "nan", "2", "inf", "1sBAD"):
            with patch.dict(os.environ, {"NOA_DECISION_TIMEOUT": value}), self.assertRaises(ValueError):
                DecisionBudget.start()

    async def test_export_and_visibility_share_one_budget_and_never_send_after_expiry(self):
        from opentelemetry.sdk.trace import TracerProvider
        lookups, forwarded = [], []
        async def oxp(request):
            lookups.append(request)
            await asyncio.sleep(0.035)
            return httpx.Response(404)
        async def upstream(request):
            forwarded.append(request)
            return httpx.Response(200)
        @contextmanager
        def sdk_tracer(**kwargs):
            yield TracerProvider().get_tracer("observe-test")
            time.sleep(0.035)
        original_client = httpx.AsyncClient
        with tempfile.TemporaryDirectory() as directory:
            mas = Path(directory) / "mas"
            mas.write_text("mas")
            with patch.dict(os.environ, {"NOA_MAS_ID_FILE": str(mas), "NOA_DECISION_TIMEOUT": "0.06s", "OTLP_HTTP_ENDPOINT": "http://collector", "OXP_API_URL": "http://oxp"}), \
                 patch("noa_demo.transport.get_tracer", sdk_tracer), \
                 patch("noa_demo.transport.httpx.AsyncClient", side_effect=lambda **kw: original_client(transport=httpx.MockTransport(oxp), **kw)):
                governance = Governance("noa-moderator", tls=False)
                started = time.monotonic()
                async with original_client(transport=httpx.MockTransport(upstream), event_hooks={"request": [governance.prepare_llm]}) as client:
                    with self.assertRaises((RuntimeError, asyncio.TimeoutError)):
                        await client.post("https://envoy:8443/llm/moderator/v1/chat/completions", json={})
                self.assertLess(time.monotonic() - started, 0.15)
                self.assertEqual(forwarded, [])
                self.assertLessEqual(len(lookups), 1)

    async def test_preparation_carries_original_deadline_and_unchanged_body(self):
        captured = []
        governance = Governance("noa-moderator", tls=False)
        async def publish(destination, body, **kw):
            captured.append(kw.get("budget"))
            await asyncio.sleep(0.01)
            return "00-" + "1" * 32 + "-" + "2" * 16 + "-01"
        governance.publish = publish
        body = b'{ "messages" : [] }'
        request = httpx.Request("POST", "https://envoy:8443/llm/moderator/v1/chat/completions", content=body)
        with patch.dict(os.environ, {"NOA_DECISION_TIMEOUT": "0.1s"}):
            before = time.time()
            await governance.prepare_llm(request)
        deadline = int(request.headers["x-ioc-decision-deadline-ms"])
        self.assertTrue((before + 0.09)*1000 <= deadline <= (before + 0.11)*1000)
        self.assertEqual(deadline, captured[0].deadline_ms)
        self.assertEqual(request.content, body)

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
