import asyncio
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import AsyncMock

import httpx
from opentelemetry.context import attach, detach, get_value, set_value

from noa_demo.shadi import ShadiMessenger, specialist_app
from noa_demo.shadi_evidence import Governance


class ObserveShadiTest(unittest.IsolatedAsyncioTestCase):
    async def test_session_crosses_held_a2a_body_into_specialist_context(self):
        app = specialist_app("schedule_agent")
        received = []
        async def execute(question):
            return get_value("session.id") or "missing-session"
        app.state.executor = SimpleNamespace(_run_specialist=execute)

        async def host(reader, writer):
            length = int.from_bytes(await reader.readexactly(4), "big")
            frame = json.loads(await reader.readexactly(length))
            received.append(frame)
            async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://test") as client:
                response = await client.post("/shadi/execute", content=frame["body"],
                    headers={"traceparent": "00-" + "1" * 32 + "-" + "2" * 16 + "-01"})
            reply = json.dumps(response.json()).encode()
            writer.write(len(reply).to_bytes(4, "big") + reply)
            await writer.drain()
            writer.close()

        with tempfile.TemporaryDirectory() as directory:
            socket = str(Path(directory) / "host.sock")
            server = await asyncio.start_unix_server(host, path=socket)
            governance = Governance("noa-moderator", tls=False)
            governance.reference = AsyncMock(return_value="00-" + "1" * 32 + "-" + "2" * 16 + "-01")
            token = attach(set_value("session.id", "native-coordinator-session"))
            try:
                result = await ShadiMessenger(governance, socket).send("schedule_agent", "Morning train?")
                self.assertEqual(result, "native-coordinator-session")
                body = received[0]["body"].encode()
                self.assertEqual(body, governance.reference.call_args.args[1])
                self.assertEqual(received[0]["session_id"], "native-coordinator-session")
                self.assertEqual(json.loads(body)["message"]["metadata"]["observe"]["session.id"],
                    "native-coordinator-session")
            finally:
                detach(token)
                server.close()
                await server.wait_closed()

    async def test_specialist_session_is_scoped_on_success_and_error(self):
        for raises in (False, True):
            with self.subTest(raises=raises):
                app = specialist_app("schedule_agent")
                async def execute(question):
                    self.assertEqual(get_value("session.id"), "incoming-native-session")
                    if raises:
                        raise RuntimeError("specialist failed")
                    return "ok"
                app.state.executor = SimpleNamespace(_run_specialist=execute)
                token = attach(set_value("session.id", "outer-session"))
                try:
                    async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://test") as client:
                        call = client.post("/shadi/execute", json={"message": {
                            "parts": [{"text": "Morning train?"}],
                            "metadata": {"observe": {"session.id": "incoming-native-session"}}}})
                        if raises:
                            with self.assertRaisesRegex(RuntimeError, "specialist failed"):
                                await call
                        else:
                            self.assertEqual((await call).json(), {"response": "ok"})
                    self.assertEqual(get_value("session.id"), "outer-session")
                finally:
                    detach(token)

    async def test_specialist_without_observe_metadata_remains_compatible(self):
        app = specialist_app("schedule_agent")
        async def execute(question):
            return get_value("session.id") or "no-session"
        app.state.executor = SimpleNamespace(_run_specialist=execute)
        async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://test") as client:
            response = await client.post("/shadi/execute", json={"message": {"parts": [{"text": "Morning train?"}]}})
        self.assertEqual(response.json(), {"response": "no-session"})
