# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import asyncio
import json
import os
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import AsyncMock, patch

import httpx
from opentelemetry.context import attach, detach, get_value, set_value

from noa_demo.shadi import ShadiMessenger, specialist_app
from noa_demo.shadi_evidence import Governance


class ObserveShadiTest(unittest.IsolatedAsyncioTestCase):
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

    async def test_custom_transport_publishes_sdk_events_before_authorization(self):
        from opentelemetry.sdk.trace import TracerProvider
        tracer = TracerProvider().get_tracer("test")
        token = attach(set_value("session.id", "native-session"))
        order, events = [], []
        def emit(attributes):
            order.append("event")
            events.append(dict(attributes))
            return {"event.id": f"native-event-{len(events)}"}
        async def send(*args, **kwargs):
            order.append("send")
            # The ID that travels is the a2a.message.sent event, which Envoy reads from the carrier too.
            self.assertEqual(kwargs.get("event_id"), "native-event-1")
            self.assertNotIn("precall_event_id", kwargs)
            self.assertEqual(kwargs.get("parent", ""), "")
            return "ok"
        try:
            with tracer.start_as_current_span("a2a_shadi_send"), \
                    patch("ioa_observe.sdk.tracing.topology.is_realtime_observability_enabled", return_value=True), \
                    patch("ioa_observe.sdk.tracing.topology.emit_runtime_event", side_effect=emit), \
                    patch("ioa_observe.sdk.tracing.runtime_event_emitter.emit_runtime_event", side_effect=emit), \
                    patch("noa_demo.shadi.dispatch", side_effect=send):
                self.assertEqual(await ShadiMessenger(Governance("noa-moderator")).send("schedule_agent", "Morning train?"), "ok")
            self.assertEqual(order, ["event", "event", "send"])
            self.assertEqual(events[0]["event.name"], "a2a.message.sent")
            self.assertEqual(events[1]["event.name"], "tool.started")
            self.assertEqual(events[1]["event.parent.id"], "native-event-1")
            # message.input is the A2A message object like the SDK's, which a CE reads by its parts.
            message = json.loads(events[0]["message.input"])
            self.assertEqual(message["parts"], [{"text": "Morning train?"}])
            self.assertNotIn("observe", message.get("metadata", {}))
        finally:
            detach(token)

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
