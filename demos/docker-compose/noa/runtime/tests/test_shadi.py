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
                self.assertEqual(received[0]["destination"], "noa-schedule-agent")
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


class ShadiPreCallEventTest(unittest.IsolatedAsyncioTestCase):
    async def send(self, text, flag, session="noa-trip-planner-mas_1234"):
        from opentelemetry.context import attach, detach, set_value

        async def host(reader, writer):
            length = int.from_bytes(await reader.readexactly(4), "big")
            await reader.readexactly(length)
            reply = json.dumps({"response": "ok"}).encode()
            writer.write(len(reply).to_bytes(4, "big") + reply)
            await writer.drain()
            writer.close()

        published = []
        with tempfile.TemporaryDirectory() as directory:
            socket = str(Path(directory) / "host.sock")
            server = await asyncio.start_unix_server(host, path=socket)
            governance = Governance("noa-moderator", tls=False)
            governance.reference = AsyncMock(return_value="00-" + "1" * 32 + "-" + "2" * 16 + "-01")
            token = attach(set_value("session.id", session)) if session else None
            try:
                with patch.dict(os.environ, {"NOA_PRE_CALL_EVENTS": flag}), \
                        patch("noa_demo.shadi.publish_tool_started", lambda *args, **kwargs: published.append(args)):
                    await ShadiMessenger(governance, socket).send("schedule_agent", text)
            finally:
                if token:
                    detach(token)
                server.close()
                await server.wait_closed()
        return published

    async def test_the_text_is_published_before_the_frame_with_the_submitted_span(self):
        (session, span, name, tool_input), = await self.send("Morning train?", "true")
        self.assertEqual(session, "noa-trip-planner-mas_1234")
        self.assertEqual((format(span.get_span_context().trace_id, "032x"), format(span.get_span_context().span_id, "016x")), ("1" * 32, "2" * 16))
        self.assertEqual(name, "a2a_message:schedule_agent")
        self.assertEqual(json.loads(tool_input), {"text": "Morning train?"})

    async def test_nothing_is_published_when_the_application_has_it_off_or_there_is_no_session(self):
        self.assertEqual(await self.send("Morning train?", "false"), [])
        self.assertEqual(await self.send("Morning train?", "true", session=None), [])
