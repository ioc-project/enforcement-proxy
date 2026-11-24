# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import asyncio
import json
from pathlib import Path
import tempfile
import time
import os
import unittest
from types import SimpleNamespace
from unittest.mock import patch
import httpx
from langchain_core.messages import HumanMessage
from unittest.mock import AsyncMock

from noa_demo.shadi import ShadiMessenger
from noa_demo.shadi_evidence import Governance, EnforcementDenied


class ShadiTest(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        provider = patch.dict(os.environ, {
            "IOC_SHADI_PROVIDER_SOCKET": "/run/provider/http.sock",
            "IOC_SHADI_PROVIDER_AI_GATEWAY_BASE_URL": "http://provider.local/providers/ai_gateway_base_url",
        })
        provider.start()
        self.addCleanup(provider.stop)
        binding = patch.dict(os.environ, {"SHADI_PEERS": '{"schedule_agent":"noa-schedule-agent"}'})
        binding.start()
        self.addCleanup(binding.stop)

    async def test_ingress_readiness_does_not_call_unmediated_moderator_http(self):
        from noa_demo.shadi import ingress_app
        client = httpx.AsyncClient(transport=httpx.ASGITransport(app=ingress_app()),
                                   base_url="http://test")
        async with client:
            with patch("noa_demo.shadi.httpx.AsyncClient", side_effect=AssertionError("direct peer HTTP")):
                response = await client.get("/ready")
        self.assertEqual(response.status_code, 200)
        self.assertEqual(response.json(), {"status": "ready"})

    async def test_moderator_runtime_supports_upstream_api_lifecycle(self):
        from noa_demo.shadi import moderator_app
        with patch("noa_demo.shadi.initialize_observe"):
            app = moderator_app()
            async with app.router.lifespan_context(app):
                self.assertTrue(app.state.runtime.ready)

    async def test_moderator_callback_serializes_native_langchain_messages(self):
        from noa_demo.shadi import moderator_app
        with patch("noa_trip_planner.multi_agent_system.ask_question", AsyncMock(return_value={
                "final_answer": "Trip planned", "messages": [HumanMessage(content="Plan Porto")]})):
            app = moderator_app()
            app.state.runtime = SimpleNamespace(require_messenger=lambda: None)
            async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://test") as client:
                response = await client.post("/shadi/ask", json={"question": "Plan Porto"})
                self.assertEqual(json.loads(response.json()["response"])["final_answer"], "Trip planned")

    async def test_private_host_receives_exact_body_and_activity_reference(self):
        os.environ["SHADI_PEERS"] = '{"schedule_agent":"selected-schedule-slot"}'
        received = []
        async def host(reader, writer):
            length = int.from_bytes(await reader.readexactly(4), "big")
            received.append(json.loads(await reader.readexactly(length)))
            reply = json.dumps({"response": "Train at 09:00"}).encode()
            writer.write(len(reply).to_bytes(4, "big") + reply)
            await writer.drain()
            writer.close()
        with tempfile.TemporaryDirectory() as directory:
            socket = str(Path(directory) / "host.sock")
            server = await asyncio.start_unix_server(host, path=socket)
            governance = Governance("noa-moderator", tls=False)
            governance.reference = AsyncMock(return_value="00-" + "1" * 32 + "-" + "2" * 16 + "-01")
            try:
                reply = await ShadiMessenger(governance, socket).send("schedule_agent", "Morning train?")
                self.assertEqual(reply, "Train at 09:00")
                self.assertEqual(received[0]["destination"], "selected-schedule-slot")
                self.assertEqual(received[0]["activity"], {"trace_id": "1" * 32, "span_id": "2" * 16})
                self.assertGreater(received[0]["decision_deadline_ms"], int(time.time()*1000))
                self.assertLessEqual(received[0]["decision_deadline_ms"], int((time.time()+2)*1000))
                self.assertEqual(received[0]["body"].encode(), governance.reference.call_args.args[1])
                self.assertIn("Morning train?", received[0]["body"])
                self.assertNotIn("session_id", received[0])
            finally:
                server.close()
                await server.wait_closed()

    async def test_missing_activity_context_does_not_open_host_socket(self):
        governance = Governance("noa-moderator", tls=False)
        governance.reference = AsyncMock(side_effect=RuntimeError("Observe activity context unavailable"))
        with self.assertRaisesRegex(RuntimeError, "Observe activity context unavailable"):
            await ShadiMessenger(governance, "/missing/socket").send("schedule_agent", "hello")

    async def test_expired_decision_budget_does_not_open_host_socket(self):
        governance = Governance("noa-moderator", tls=False)
        async def reference(*args, **kwargs):
            await asyncio.sleep(0.025)
            return "00-" + "1" * 32 + "-" + "2" * 16 + "-01"
        governance.reference = reference
        with patch.dict(os.environ, {"NOA_DECISION_TIMEOUT": "10ms"}), self.assertRaises(TimeoutError):
            await ShadiMessenger(governance, "/missing/socket").send("schedule_agent", "hello")


    async def test_observe_session_is_sent_to_the_host_as_a_pointer_for_the_ce(self):
        from opentelemetry.context import attach, detach, set_value
        received = []
        async def host(reader, writer):
            length = int.from_bytes(await reader.readexactly(4), "big")
            received.append(json.loads(await reader.readexactly(length)))
            reply = json.dumps({"response": "ok"}).encode()
            writer.write(len(reply).to_bytes(4, "big") + reply)
            await writer.drain()
            writer.close()
        with tempfile.TemporaryDirectory() as directory:
            socket = str(Path(directory) / "host.sock")
            server = await asyncio.start_unix_server(host, path=socket)
            governance = Governance("noa-moderator", tls=False)
            governance.reference = AsyncMock(return_value="00-" + "1" * 32 + "-" + "2" * 16 + "-01")
            token = attach(set_value("session.id", "noa-trip-planner-mas_1234"))
            try:
                await ShadiMessenger(governance, socket).send("schedule_agent", "Morning train?")
                self.assertEqual(received[0]["session_id"], "noa-trip-planner-mas_1234")
                self.assertEqual(set(received[0]), {"destination", "body", "activity", "decision_deadline_ms", "session_id"})
            finally:
                detach(token)
                server.close()
                await server.wait_closed()
