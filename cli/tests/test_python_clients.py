# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Optional integrations. Install the gateway extra and the application's framework versions."""
from importlib.metadata import PackageNotFoundError, version
from pathlib import Path
import runpy
import json
import os
import unittest
from unittest.mock import patch

from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.runtime import agent, agent_middleware, current_agent


def installed(package):
    try:
        return version(package)
    except PackageNotFoundError:
        return ''


@unittest.skipUnless(installed('httpx') and installed('opentelemetry-api'), 'requires gateway extra')
class ClientTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        from ioc_proxy_cli import gateway_http
        from opentelemetry import trace

        self.http = gateway_http
        ctx = trace.SpanContext(1, 2, False, trace.TraceFlags(1))
        self.activity = trace.use_span(trace.NonRecordingSpan(ctx))
        self.parent = f'00-{1:032x}-{2:016x}-01'

    def test_closed_transport(self):
        with self.http.model_client() as client, patch('ioc_proxy_cli.runtime.connection') as connect:
            with self.assertRaises(SetupError), agent('a'):
                client.post('/chat/completions', json={})  # no activity
            with self.activity, patch.dict(os.environ, IOC_PYTHON_CLIENTS='fixture'):
                with self.assertRaises(SetupError):
                    client.post('/chat/completions', json={})  # no scope
                with agent('a'):
                    for path, body, headers in (
                        ('https://other.invalid/v1/chat/completions', {}, {}),
                        ('/responses', {}, {}),
                        ('/chat/completions?x=1', {}, {}),
                        ('/chat/completions', {'stream': True}, {}),
                        ('/chat/completions', {}, {'traceparent': 'stale'}),
                    ):
                        with self.subTest(path=path), self.assertRaises(SetupError):
                            client.post(path, json=body, headers=headers)
            connect.assert_not_called()

    async def test_reused_transport_does_not_capture_first_caller(self):
        calls = []

        def send(setting, payload, **kwargs):
            calls.append((current_agent(), setting, kwargs['traceparent'], kwargs['headers']))
            return 403, b'{}'

        with self.activity, patch.object(self.http, 'post_json', side_effect=send):
            async with self.http.async_model_client('AI_GATEWAY_BASE_URL') as client:
                for key in ('a', 'b'):
                    with agent(key):
                        result = await client.post('/chat/completions', json={},
                                                   headers={'authorization': 'Bearer fixture', 'x-agent': 'other'})
                        self.assertEqual(result.status_code, 403)
        self.assertEqual(calls, [(k, 'AI_GATEWAY_BASE_URL', self.parent, {'authorization': 'Bearer fixture'})
                                 for k in ('a', 'b')])

    @unittest.skipUnless(installed('langgraph') and installed('langchain-openai') and installed('opentelemetry-sdk'),
                         'requires LangGraph, langchain-openai and opentelemetry-sdk')
    async def test_example_restores_identity_across_three_real_framework_calls(self):
        from opentelemetry import trace
        from opentelemetry.sdk.trace import TracerProvider

        calls = []

        def send(setting, payload, **kwargs):
            calls.append((current_agent(), kwargs['traceparent']))
            reply = {'id': 'chatcmpl-1', 'object': 'chat.completion', 'model': 'demo', 'created': 1,
                     'choices': [{'message': {'role': 'assistant', 'content': 'ok'},
                                  'index': 0, 'finish_reason': 'stop'}]}
            return 200, json.dumps(reply).encode()

        example = runpy.run_path(str(Path(__file__).parents[1] / 'examples/app.py'))
        provider = TracerProvider()
        self.addCleanup(provider.shutdown)
        with patch.object(trace, 'get_tracer', provider.get_tracer), patch.dict(
                os.environ, OPENAI_API_KEY='fixture', MODEL_NAME='demo'), patch.object(
                self.http, 'post_json', side_effect=send), patch('builtins.print'):
            await example['main']()
        self.assertEqual([key for key, _ in calls], ['analyst', 'researcher', 'supervisor'])
        self.assertEqual(len({parent.split('-')[1] for _, parent in calls}), 1)
        self.assertEqual(len({parent.split('-')[2] for _, parent in calls}), 3)
        self.assertIsNone(current_agent())

    @unittest.skipUnless(installed('langchain').startswith('1.') and installed('langchain-openai'),
                         'requires LangChain 1.x and langchain-openai')
    async def test_create_agent_sync_and_async_model_and_tool(self):
        from langchain.agents import create_agent
        from langchain_openai import ChatOpenAI

        calls = []

        def lookup() -> str:
            """Look up the requested item."""
            calls.append(('tool', current_agent()))
            return 'ok'

        def send(setting, payload, **kwargs):
            calls.append(('model', current_agent()))
            done = payload['messages'][-1]['role'] == 'tool'
            message = {'role': 'assistant', 'content': 'ok' if done else ''}
            if not done:
                message['tool_calls'] = [{'id': 'call_1', 'type': 'function',
                                          'function': {'name': 'lookup', 'arguments': '{}'}}]
            result = {'id': 'chatcmpl-1', 'object': 'chat.completion', 'created': 1, 'model': 'demo',
                      'choices': [{'message': message, 'index': 0, 'finish_reason': 'stop' if done else 'tool_calls'}]}
            return 200, json.dumps(result).encode()

        with self.activity, patch.object(self.http, 'post_json', side_effect=send), agent('outer'):
            with self.http.model_client() as sync_http:
                async with self.http.async_model_client() as http:
                    model = ChatOpenAI(model='demo', api_key='fixture', base_url=self.http.MODEL_BASE_URL,
                                       http_client=sync_http, http_async_client=http, max_retries=0)
                    run = create_agent(model, tools=[lookup], middleware=[agent_middleware('inner')])
                    request = {'messages': [{'role': 'user', 'content': 'test'}]}
                    run.invoke(request)
                    self.assertEqual(current_agent(), 'outer')
                    await run.ainvoke(request)
                    self.assertEqual(current_agent(), 'outer')
        self.assertEqual(calls, [('model', 'inner'), ('tool', 'inner'), ('model', 'inner')] * 2)
