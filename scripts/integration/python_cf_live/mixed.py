# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""LangGraph -> LangChain -> Python handoffs with the shared model client."""
import asyncio
import os
from typing import TypedDict

from langchain_core.runnables import RunnableLambda
from langchain_openai import ChatOpenAI
from langgraph.graph import END, START, StateGraph
from opentelemetry import trace
from opentelemetry.sdk.trace import TracerProvider

from ioc_proxy_cli.gateway_http import MODEL_BASE_URL, async_model_client, model_client
from ioc_proxy_cli.handoff import internal_agent
from ioc_proxy_cli.runtime import as_agent, current_agent


class State(TypedDict):
    question: str


async def main():
    trace.set_tracer_provider(TracerProvider())
    tracer = trace.get_tracer(__name__)
    with model_client() as sync_http:
        async with async_model_client() as http:
            model = ChatOpenAI(model=os.environ.get('MODEL_NAME', 'demo'), api_key='local-fixture', base_url=MODEL_BASE_URL,
                               http_client=sync_http, http_async_client=http, max_retries=0)

            @internal_agent('three')
            async def plain(question):
                with tracer.start_as_current_span('model'):
                    result = await model.ainvoke(question)
                    assert result.content

            @internal_agent('two')
            async def research(question):
                await plain(question)
                assert current_agent() == 'two'

            chain = RunnableLambda(research)

            @as_agent('one')
            async def supervise(state):
                await chain.ainvoke(state['question'])
                assert current_agent() == 'one'
                return state

            graph = StateGraph(State)
            graph.add_node('supervise', supervise)
            graph.add_edge(START, 'supervise')
            graph.add_edge('supervise', END)
            with tracer.start_as_current_span('mixed') as span:
                print('TRACE', format(span.get_span_context().trace_id, '032x'))
                await graph.compile().ainvoke({'question': 'Pick one.'})


if __name__ == '__main__':
    asyncio.run(main())
