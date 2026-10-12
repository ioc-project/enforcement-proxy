"""Exercise real A2A protobuf HTTP and ingress, with independent execution counts."""
import unittest
from unittest.mock import AsyncMock, patch
import asyncio

import httpx
from fastapi import FastAPI
from a2a.server.request_handlers import DefaultRequestHandler
from a2a.server.tasks import InMemoryTaskStore
from a2a.server.routes import create_rest_routes, add_a2a_routes_to_fastapi
from noa_trip_planner.a2a.executor import SpecialistAgentExecutor
from noa_demo.app import HttpMessenger, http_cards, ingress_app, count_executions
from noa_demo.transport import Governance


class AppTest(unittest.IsolatedAsyncioTestCase):
    async def test_ingress_propagates_the_same_publication_deadline(self):
        seen = []
        async def destination(request):
            seen.append(request)
            return httpx.Response(200, json={"answer": "ok"})
        governance = Governance("noa-caller", tls=False)
        governance.publish = AsyncMock(return_value="00-" + "1" * 32 + "-" + "2" * 16 + "-01")
        governance.client = lambda: httpx.AsyncClient(transport=httpx.MockTransport(destination))
        async with httpx.AsyncClient(transport=httpx.ASGITransport(app=ingress_app(governance)), base_url="http://test") as client:
            self.assertEqual((await client.post("/ask", json={"question": "Plan Porto"})).status_code, 200)
        budget = governance.publish.call_args.kwargs.get("budget")
        self.assertIsNotNone(budget, "Ingress restarted/dropped the publication decision budget")
        self.assertEqual(seen[0].headers["x-ioc-decision-deadline-ms"], str(budget.deadline_ms))

    async def test_expired_ingress_publication_never_dispatches(self):
        seen = []
        async def destination(request):
            seen.append(request)
            return httpx.Response(200, json={})
        governance = Governance("noa-caller", tls=False)
        async def delayed_publish(*args, **kwargs):
            await asyncio.sleep(.03)
            return "00-" + "1" * 32 + "-" + "2" * 16 + "-01"
        governance.publish = delayed_publish
        governance.client = lambda: httpx.AsyncClient(transport=httpx.MockTransport(destination))
        with patch.dict("os.environ", {"NOA_DECISION_TIMEOUT": "10ms"}):
            async with httpx.AsyncClient(transport=httpx.ASGITransport(app=ingress_app(governance)), base_url="http://test") as client:
                self.assertEqual((await client.post("/ask", json={"question": "Plan Porto"})).status_code, 503)
        self.assertEqual(seen, [])

    async def test_execution_count_is_independent_of_proxy_audit(self):
        app = FastAPI()
        count_executions(app, {"/ask"})
        @app.post("/ask")
        def ask():
            return {"answer": "executed"}
        async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://test") as client:
            self.assertEqual((await client.get("/execution-count")).json(), {"count": 0})
            await client.post("/ask")
            self.assertEqual((await client.get("/execution-count")).json(), {"count": 1})

    async def test_http_a2a_executes_upstream_executor_and_returns_task_text(self):
        calls = []
        class Specialist:
            name = "schedule_agent"
            async def answer(self, question):
                calls.append(question)
                return "Train departs at 09:00"
        app = FastAPI()
        handler = DefaultRequestHandler(agent_executor=SpecialistAgentExecutor(Specialist()),
            task_store=InMemoryTaskStore(), agent_card=http_cards()["schedule_agent"])
        add_a2a_routes_to_fastapi(app, rest_routes=create_rest_routes(handler, path_prefix="/a2a/schedule_agent"))
        governance = Governance("noa-moderator", tls=False)
        governance.publish = AsyncMock(return_value="00-" + "1" * 32 + "-" + "2" * 16 + "-01")
        client = httpx.AsyncClient(transport=httpx.ASGITransport(app=app), event_hooks={
            "request": [governance.prepare_a2a], "response": [governance.check_response]})
        messenger = HttpMessenger(governance, http_client=client)
        try:
            answer = await messenger.send("schedule_agent", "Morning train?")
            self.assertEqual(answer, "Train departs at 09:00")
            self.assertEqual(calls, ["Morning train?"])
        finally:
            await messenger.close()

    async def test_ingress_publication_outage_never_reaches_moderator(self):
        governance = Governance("noa-caller", tls=False)
        governance.publish = AsyncMock(side_effect=RuntimeError("OXP unavailable"))
        async with httpx.AsyncClient(transport=httpx.ASGITransport(app=ingress_app(governance)), base_url="http://test") as client:
            response = await client.post("/ask", json={"question": "Plan Porto"})
        self.assertEqual(response.status_code, 503)
