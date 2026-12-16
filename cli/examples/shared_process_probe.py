# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Offline context probe. Run as a standalone process with Observe and LangGraph."""
import asyncio
import os
from typing import TypedDict
from unittest.mock import patch

os.environ.update(OBSERVE_METRICS_ENABLED='false', LANGCHAIN_TRACING_V2='false', LANGSMITH_TRACING='false')

from ioc_proxy_cli.runtime import as_agent, current_agent
from ioa_observe.sdk import Observe
from ioa_observe.sdk.instruments import Instruments
from ioa_observe.sdk.decorators import agent
from ioa_observe.sdk.tracing import session_start
from langchain_core.runnables import RunnableLambda
from langgraph.graph import START, END, StateGraph
from opentelemetry import trace
from opentelemetry.context import get_value
from opentelemetry.exporter.otlp.proto.http._log_exporter import OTLPLogExporter
from opentelemetry.sdk._logs.export import LogRecordExportResult
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter


class State(TypedDict):
    run: int


async def main():
    Observe.init('shared-process-probe', exporter=InMemorySpanExporter(), disable_batch=True,
                 instruments={Instruments.LANGCHAIN})
    samples = []

    async def before_call(run, expected):
        await asyncio.sleep(0)
        span = trace.get_current_span()
        assert current_agent() == expected
        with trace.get_tracer(__name__).start_as_current_span('mock.send') as activity:
            ctx = activity.get_span_context()
        samples.append((run, expected, get_value('agent_id'), span.attributes.get('agent_id'),
                        ctx.trace_id, ctx.span_id, get_value('workflow_name'), current_agent()))

    @as_agent('analyst')
    @agent(name='analyst')
    async def plain(run):
        await before_call(run, 'analyst')

    @as_agent('researcher')
    @agent(name='researcher')
    async def research(run):
        await before_call(run, 'researcher')
        await plain(run)
        await before_call(run, 'researcher')

    chain = RunnableLambda(research)

    @as_agent('supervisor')
    @agent(name='supervisor')
    async def supervise(state):
        await before_call(state['run'], 'supervisor')
        await chain.ainvoke(state['run'])
        await before_call(state['run'], 'supervisor')
        return state

    builder = StateGraph(State)
    builder.add_node('supervisor', supervise)
    builder.add_edge(START, 'supervisor')
    builder.add_edge('supervisor', END)
    graph = builder.compile()
    with session_start():
        await asyncio.gather(*(graph.ainvoke({'run': i}) for i in range(4)))
    for run in range(4):
        rows = [row for row in samples if row[0] == run]
        assert [row[1] for row in rows] == ['supervisor', 'researcher', 'analyst', 'researcher', 'supervisor']
        assert all(row[4] and row[5] for row in rows)
        assert len({row[5] for row in rows}) == 5
    assert len({row[5] for row in samples}) == 20
    for index, source in [(2, 'context.agent_id'), (3, 'span.agent_id'), (6, 'workflow_name'), (7, 'explicit')]:
        print(source, 'matches:', sum(row[1] == row[index] for row in samples), '/', len(samples))
    print('First run (expected, workflow_name):', [(r[1], r[6]) for r in samples if r[0] == 0])
    assert current_agent() is None

    @agent(name='sync-control')
    def sync_control():
        print('Sync control (context, span):', get_value('agent_id'),
              trace.get_current_span().attributes.get('agent_id'))

    with session_start():
        sync_control()


if __name__ == '__main__':
    with patch.object(OTLPLogExporter, 'export', return_value=LogRecordExportResult.SUCCESS):
        asyncio.run(main())
