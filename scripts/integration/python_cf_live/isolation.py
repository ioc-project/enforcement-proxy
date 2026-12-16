# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Exercise a running client's real mTLS routes under overlapping agent scopes."""
import asyncio
import json
import os
from pathlib import Path
import secrets
import sys

from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.runtime import agent, current_agent, post_json


async def isolation(keys):
    async def child(key, ready):
        with agent(key):
            ready.set()
            await asyncio.sleep(0)
            assert current_agent() == key
            if key == keys[0]:
                raise ValueError('injected')
            await asyncio.Future()

    async def task(key):
        with agent(key):
            ready = asyncio.Event()
            other = keys[(keys.index(key) + 1) % len(keys)]
            nested = asyncio.create_task(child(other, ready))
            await ready.wait()
            if other != keys[0]:
                nested.cancel()
            try:
                await nested
            except (ValueError, asyncio.CancelledError):
                pass
            else:
                raise AssertionError('fault was not exercised')
            assert current_agent() == key
        assert current_agent() is None

    await asyncio.gather(*(task(key) for key in keys))
    parent = '00-' + secrets.token_hex(16) + '-' + secrets.token_hex(8) + '-01'
    with agent('not-declared'):
        try:
            post_json('OPENAI_BASE_URL', {}, traceparent=parent)
        except SetupError as exc:
            assert 'unknown logical agent' in str(exc)
        else:
            raise AssertionError('unknown identity accepted')
    assert current_agent() is None


async def batch(size):
    barrier = asyncio.Barrier(size)

    async def one(index):
        key = ('one', 'two', 'three', 'denied')[index % 4]
        trace, span = secrets.token_hex(16), secrets.token_hex(8)
        with agent(key):
            await barrier.wait()
            status, _ = await asyncio.to_thread(
                post_json, 'OPENAI_BASE_URL', {'model': 'demo', 'messages': [{'role': 'user', 'content': 'test'}]},
                traceparent=f'00-{trace}-{span}-01')
            assert current_agent() == key and status == (403 if key == 'denied' else 200), (key, status)
        assert current_agent() is None
        return trace, span, key

    print(json.dumps(await asyncio.gather(*(one(i) for i in range(size)))))


if __name__ == '__main__':
    keys = list(json.loads(Path(os.environ['IOC_PYTHON_CLIENTS']).read_text())['agents'])
    asyncio.run(isolation(keys))
    if len(sys.argv) > 1:
        asyncio.run(batch(int(sys.argv[1])))
