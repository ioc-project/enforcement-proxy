# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Mixed-process application for TestLocalPythonEnvoy. Activity IDs match the Go fixture."""
import asyncio
from typing import TypedDict

from langchain_core.runnables import RunnableConfig, RunnableLambda
from langchain_openai import ChatOpenAI
from langgraph.graph import END, START, StateGraph
from openai import AsyncOpenAI, PermissionDeniedError
from opentelemetry import trace

from ioc_proxy_cli.gateway_http import MODEL_BASE_URL, async_model_client, model_client
from ioc_proxy_cli.runtime import as_agent, current_agent, post_json


class State(TypedDict):
    prompt: str


def activity(index):
    ctx = trace.SpanContext(index, index, False, trace.TraceFlags(1))
    return trace.use_span(trace.NonRecordingSpan(ctx))


async def main():
    with model_client() as sync_http, activity(1):
        async with async_model_client() as http:
            options = dict(api_key='fixture', base_url=MODEL_BASE_URL, max_retries=0)
            model = ChatOpenAI(model='demo', http_client=sync_http, http_async_client=http, **options)
            sdk = AsyncOpenAI(http_client=http, **options)

            @as_agent('analyst')
            async def analyze(prompt):
                with activity(2):
                    try:
                        await sdk.chat.completions.create(
                            model='demo', messages=[{'role': 'user', 'content': prompt}])
                    except PermissionDeniedError:
                        assert current_agent() == 'analyst'
                        return
                    raise AssertionError('denied model invocation succeeded')

            @as_agent('worker')
            async def research(prompt):
                with activity(3):
                    tool = {'jsonrpc': '2.0', 'id': 1, 'method': 'tools/call',
                            'params': {'name': 'demo', 'arguments': {}}}
                    _, response = await asyncio.gather(
                        analyze(prompt), asyncio.to_thread(post_json, 'MCP_SERVER_URL', tool))
                    assert response[0] == 200 and current_agent() == 'worker'

            chain = RunnableLambda(research)

            @as_agent('supervisor')
            async def supervise(state: State, config: RunnableConfig):
                assert config['configurable']['test'] == 42
                reply, _ = await asyncio.gather(model.ainvoke(state['prompt']), chain.ainvoke(state['prompt']))
                assert reply.content == 'ok' and current_agent() == 'supervisor'
                return state

            builder = StateGraph(State)
            builder.add_node('entry', supervise)
            builder.add_edge(START, 'entry')
            builder.add_edge('entry', END)
            await builder.compile().ainvoke({'prompt': 'test'}, config={'configurable': {'test': 42}})
            assert current_agent() is None


asyncio.run(main())
