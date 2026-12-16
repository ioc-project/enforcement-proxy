# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Run with radar-python.yaml in an application with an active OpenTelemetry provider."""
import asyncio
import os
from typing import TypedDict

from langchain_core.runnables import RunnableLambda
from langchain_openai import ChatOpenAI
from langgraph.graph import END, START, StateGraph
from openai import AsyncOpenAI
from opentelemetry import trace

from ioc_proxy_cli.gateway_http import MODEL_BASE_URL, async_model_client, model_client
from ioc_proxy_cli.runtime import as_agent


class State(TypedDict):
    question: str
    answer: str


def build_graph(model, sdk, model_name):
    tracer = trace.get_tracer(__name__)

    @as_agent('analyst')
    async def analyze(question):
        with tracer.start_as_current_span('analyst.chat'):
            reply = await sdk.chat.completions.create(
                model=model_name, messages=[{'role': 'user', 'content': question}])
            return reply.choices[0].message.content

    @as_agent('researcher')
    async def research(question):
        draft = await analyze(question)
        with tracer.start_as_current_span('researcher.chat'):
            reply = await model.ainvoke(f'Check the reasoning in this draft: {draft}')
            return reply.content

    chain = RunnableLambda(research)

    @as_agent('supervisor')
    async def supervise(state: State):
        review = await chain.ainvoke(state['question'])
        with tracer.start_as_current_span('supervisor.chat'):
            reply = await model.ainvoke(f"Answer {state['question']} using this review: {review}")
            return {'answer': reply.content}

    graph = StateGraph(State)
    graph.add_node('supervise', supervise)
    graph.add_edge(START, 'supervise')
    graph.add_edge('supervise', END)
    return graph.compile()


async def main():
    name = os.environ['MODEL_NAME']
    options = dict(base_url=MODEL_BASE_URL, api_key=os.environ['OPENAI_API_KEY'], max_retries=0)
    with model_client() as sync_http:
        async with async_model_client() as http:
            model = ChatOpenAI(model=name, http_client=sync_http, http_async_client=http, **options)
            sdk = AsyncOpenAI(http_client=http, **options)
            graph = build_graph(model, sdk, name)
            with trace.get_tracer(__name__).start_as_current_span('example.run') as span:
                if not span.get_span_context().is_valid:
                    raise RuntimeError('Configure application tracing before running this example')
                print(f'Trace {span.get_span_context().trace_id:032x}', flush=True)
                result = await graph.ainvoke({'question': 'How does a solar eclipse happen?'})
                print(result['answer'])


if __name__ == '__main__':
    asyncio.run(main())
