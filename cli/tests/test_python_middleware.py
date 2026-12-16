# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import asyncio
import inspect
from unittest import IsolatedAsyncioTestCase

from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.runtime import agent, as_agent, current_agent


class ScopeTests(IsolatedAsyncioTestCase):
    async def test_nested_tasks_errors_and_threads(self):
        @as_agent('analyst')
        def plain(value: int):
            self.assertEqual(current_agent(), 'analyst')
            if value == 0:
                raise ValueError
            return value

        @as_agent('researcher')
        async def research(value: int):
            await asyncio.sleep(0)
            self.assertEqual(current_agent(), 'researcher')
            try:
                return await asyncio.to_thread(plain, value)
            finally:
                self.assertEqual(current_agent(), 'researcher')

        self.assertEqual(plain.__name__, 'plain')
        self.assertTrue(inspect.iscoroutinefunction(research))
        self.assertIs(inspect.signature(research).parameters['value'].annotation, int)
        with agent('supervisor'):
            with self.assertRaises(ValueError):
                await research(0)
            self.assertEqual(current_agent(), 'supervisor')
            self.assertEqual(await asyncio.gather(research(1), research(2)), [1, 2])
            self.assertEqual(current_agent(), 'supervisor')
        self.assertIsNone(current_agent())

    async def test_cancellation(self):
        entered = asyncio.Event()

        @as_agent('worker')
        async def worker():
            entered.set()
            await asyncio.Future()

        async def supervisor():
            with agent('supervisor'):
                try:
                    await worker()
                finally:
                    self.assertEqual(current_agent(), 'supervisor')

        task = asyncio.create_task(supervisor())
        await entered.wait()
        task.cancel()
        with self.assertRaises(asyncio.CancelledError):
            await task
        self.assertIsNone(current_agent())

    def test_unsupported_bindings(self):
        with self.assertRaises(SetupError):
            as_agent('../key')
        with self.assertRaises(SetupError):
            @as_agent('worker')
            def stream():
                yield 1

        with self.assertRaises(SetupError):
            @as_agent('worker')
            async def async_stream():
                yield 1
