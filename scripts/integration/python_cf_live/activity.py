# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Local and container proof against a provisioned four-agent test MAS."""
import asyncio
import os
from pathlib import Path
import time
from ioc_proxy_cli.runtime import agent, as_agent, current_agent, post_json
from ioc_proxy_cli.handoff import internal_agent, HandoffDenied
from opentelemetry import trace
from opentelemetry.sdk.trace import TracerProvider

trace.set_tracer_provider(TracerProvider())
tracer = trace.get_tracer(__name__)
executed = []


@internal_agent('three')
def denied():
    executed.append('denied')
    raise AssertionError('forbidden function executed')


@internal_agent('three')
def third():
    executed.append(current_agent())
    with tracer.start_as_current_span('tools'):
        status, body = post_json('MCP_SERVER_URL', {'jsonrpc': '2.0', 'id': 1, 'method': 'tools/call',
                                                     'params': {'name': 'demo', 'arguments': {}}})
        assert status == 200, (status, body)


@internal_agent('two')
async def second():
    executed.append(current_agent())
    await asyncio.to_thread(third)
    assert current_agent() == 'two'


@as_agent('one')
async def first():
    try:
        denied()
    except HandoffDenied:
        pass
    else:
        raise AssertionError('missing internal denial')
    assert current_agent() == 'one'
    await second()
    assert current_agent() == 'one'
    with tracer.start_as_current_span('allowed.model'):
        status, _ = await asyncio.to_thread(post_json, 'OPENAI_BASE_URL',
                                           {'model': 'demo', 'messages': [{'role':'user','content':'test'}]})
        assert status == 200, status


@as_agent('denied')
async def external_denial():
    with tracer.start_as_current_span('blocked.model'):
        status, body = await asyncio.to_thread(post_json, 'OPENAI_BASE_URL', {'model':'demo','messages':[]})
        assert status == 403, (status,body)


async def main():
    with tracer.start_as_current_span('qualification') as span:
        print('TRACE', format(span.get_span_context().trace_id,'032x'),flush=True)
        role = os.environ.get('PROOF_ROLE')
        if role and role.startswith('dedicated-'):
            key = role.removeprefix('dedicated-')
            with tracer.start_as_current_span('dedicated.model'):
                with agent(key):
                    status, _ = post_json('OPENAI_BASE_URL', {'model': 'demo', 'messages': [
                        {'role': 'user', 'content': 'test'}]})
                    assert status == (403 if key == 'denied' else 200)
        elif role == 'shared':
            await first()
        elif role == 'worker':
            await external_denial()
        else:
            await asyncio.gather(first(), external_denial())
    assert executed == (['two', 'three'] if role in (None, 'shared', 'all') else [])
    assert current_agent() is None
    if os.environ.get('PROOF_ISOLATION'):
        import json
        from isolation import isolation
        keys = list(json.loads(Path(os.environ['IOC_PYTHON_CLIENTS']).read_text())['agents'])
        await isolation(keys)
        print('ISOLATED', flush=True)
    if role:
        Path('/tmp/ready').touch()
        time.sleep(300)


if __name__ == '__main__':
    asyncio.run(main())
