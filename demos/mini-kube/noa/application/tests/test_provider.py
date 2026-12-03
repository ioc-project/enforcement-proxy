# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import asyncio
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import httpx
from noa_trip_planner import http_clients
from noa_trip_planner.agents import ModeratorAgent, ScheduleAgent
from opentelemetry import metrics, trace
from opentelemetry.instrumentation.langchain.callback_handler import TraceloopCallbackHandler
from opentelemetry.sdk.trace import TracerProvider

from noa_demo import provider
from noa_demo.shadi import moderator_app


class ProviderTest(unittest.IsolatedAsyncioTestCase):
    async def test_missing_or_inconsistent_binding_stops_moderator_startup(self):
        for socket, base in (
            ("", ""),
            (provider.SOCKET, "https://direct.example/v1"),
            ("/tmp/another.sock", provider.BASE_URL),
        ):
            with self.subTest(socket=socket, base=base), patch.dict(os.environ, {
                "IOC_SHADI_PROVIDER_SOCKET": socket,
                "IOC_SHADI_PROVIDER_AI_GATEWAY_BASE_URL": base,
                "AI_GATEWAY_BASE_URL": "https://direct.example/v1",
            }):
                app = moderator_app()
                with self.assertRaisesRegex(RuntimeError, "generated AI gateway IPC binding"):
                    async with app.router.lifespan_context(app):
                        self.fail("moderator started without the operator binding")

    def test_request_requires_the_exact_route_and_an_active_trace(self):
        with self.assertRaisesRegex(ValueError, "differs from the configured provider route"):
            provider.prepare(httpx.Request("POST", "https://direct.example/v1/chat/completions"))
        with self.assertRaisesRegex(RuntimeError, "requires a current Observe trace"):
            provider.prepare(httpx.Request("POST", provider.CHAT_URL, headers={
                "traceparent": "00-" + "1" * 32 + "-" + "2" * 16 + "-01",
            }))

    async def test_upstream_moderator_and_specialist_clients_use_exact_unix_http_route(self):
        received = []
        original_options = http_clients.model_client_options
        original_model = http_clients.ChatOpenAI
        meter = metrics.get_meter(__name__)
        instrumentation = TraceloopCallbackHandler(
            TracerProvider().get_tracer(__name__),
            meter.create_histogram("test.model.duration"),
            meter.create_histogram("test.model.tokens"),
        )

        async def receive(reader, writer):
            try:
                head = (await reader.readuntil(b"\r\n\r\n")).decode().split("\r\n")
                headers = {k.lower(): v.strip() for k, v in (line.split(":", 1) for line in head[1:] if line)}
                body = json.loads(await reader.readexactly(int(headers["content-length"])))
                spans = [holder.span.get_span_context() for holder in instrumentation.spans.values()]
                received.append((head[0], headers, body, spans))
                result = json.dumps({
                    "id": "completion", "object": "chat.completion", "created": 1,
                    "model": "test-model",
                    "choices": [{"index": 0, "finish_reason": "stop", "message": {
                        "role": "assistant", "content": "Mediated model reply",
                    }}],
                }).encode()
                writer.write(b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\n"
                             + f"Content-Length: {len(result)}\r\n\r\n".encode() + result)
                await writer.drain()
            finally:
                writer.close()
                await writer.wait_closed()

        with tempfile.TemporaryDirectory() as directory:
            socket = str(Path(directory) / "provider.sock")
            server = await asyncio.start_unix_server(receive, path=socket)
            async with server:
                with patch.object(provider, "SOCKET", socket), patch.dict(os.environ, {
                    "IOC_SHADI_PROVIDER_SOCKET": socket,
                    "IOC_SHADI_PROVIDER_AI_GATEWAY_BASE_URL": provider.BASE_URL,
                    "AI_GATEWAY_BASE_URL": "https://direct.example/v1",
                    "AI_GATEWAY_API_KEY": "test-key",
                    "NOA_LLM_MODEL": "test-model",
                    "HTTP_PROXY": "http://proxy.example",
                }):
                    context = trace.SpanContext(
                        trace_id=int("1" * 32, 16), span_id=int("2" * 16, 16),
                        is_remote=False, trace_flags=trace.TraceFlags(1),
                    )
                    with patch("noa_demo.shadi.initialize_observe"), trace.use_span(trace.NonRecordingSpan(context)):
                        app = moderator_app()
                        async with app.router.lifespan_context(app):
                            for agent in (ModeratorAgent("Test"), ScheduleAgent("Test", [])):
                                config = {"callbacks": [instrumentation]}
                                async_reply = await agent.llm.ainvoke("Plan Porto", config=config)
                                sync_reply = await asyncio.to_thread(agent.llm.invoke, "Plan Porto", config=config)
                                self.assertEqual(async_reply.content, "Mediated model reply")
                                self.assertEqual(sync_reply.content, "Mediated model reply")
                    self.assertEqual(os.environ["AI_GATEWAY_BASE_URL"], "https://direct.example/v1")
        self.assertIs(http_clients.model_client_options, original_options)
        self.assertIs(http_clients.ChatOpenAI, original_model)
        self.assertEqual(len(received), 4)
        model_spans = set()
        for request, headers, body, spans in received:
            self.assertEqual(request, "POST /providers/ai_gateway_base_url/chat/completions HTTP/1.1")
            self.assertEqual(headers["host"], "provider.local")
            self.assertEqual(len(spans), 1)
            model_span = spans[0]
            self.assertEqual(model_span.trace_id, context.trace_id)
            self.assertEqual(headers["traceparent"], f"00-{model_span.trace_id:032x}-{model_span.span_id:016x}-01")
            model_spans.add(model_span.span_id)
            self.assertEqual(headers["authorization"], "Bearer test-key")
            self.assertEqual(body["model"], "test-model")
        self.assertEqual(len(model_spans), 4)

    async def test_provider_restores_upstream_factory_and_closes_clients_after_error(self):
        original_factory = http_clients.create_model_client
        original_options = http_clients.model_client_options
        original_model = http_clients.ChatOpenAI
        for original_url in (None, "https://direct.example/v1"):
            with self.subTest(original_url=original_url), patch.dict(os.environ, {
                "IOC_SHADI_PROVIDER_SOCKET": provider.SOCKET,
                "IOC_SHADI_PROVIDER_AI_GATEWAY_BASE_URL": provider.BASE_URL,
                "AI_GATEWAY_API_KEY": "test-key",
                "NOA_LLM_MODEL": "test-model",
            }):
                if original_url is None:
                    os.environ.pop("AI_GATEWAY_BASE_URL", None)
                else:
                    os.environ["AI_GATEWAY_BASE_URL"] = original_url
                with self.assertRaisesRegex(RuntimeError, "application startup failed"):
                    async with provider.model_provider():
                        self.assertIs(http_clients.create_model_client, original_factory)
                        model = http_clients.create_model_client()
                        self.assertEqual(model.openai_api_base, provider.BASE_URL)
                        self.assertEqual(model.model_name, "test-model")
                        self.assertEqual(model.max_retries, 0)
                        self.assertFalse(model.use_responses_api)
                        self.assertFalse(model.http_client.is_closed)
                        self.assertFalse(model.http_async_client.is_closed)
                        raise RuntimeError("application startup failed")
                self.assertIs(http_clients.model_client_options, original_options)
                self.assertIs(http_clients.ChatOpenAI, original_model)
                self.assertEqual(os.environ.get("AI_GATEWAY_BASE_URL"), original_url)
                self.assertTrue(model.http_client.is_closed)
                self.assertTrue(model.http_async_client.is_closed)
