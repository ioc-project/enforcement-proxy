# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import asyncio
from contextlib import nullcontext
import json
import os
from pathlib import Path
import tempfile
import threading
from unittest import IsolatedAsyncioTestCase
from unittest.mock import Mock, patch

from ioc_proxy_cli import handoff
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.runtime import agent, current_agent

PARENT = '00-' + 'a' * 32 + '-' + 'b' * 16 + '-01'
RECEIPT = '11111111-2222-3333-4444-555555555555'


class HandoffTests(IsolatedAsyncioTestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.path = Path(root.name) / 'clients.json'
        self.data = dict(host='127.0.0.1', port=18444, internal_port=18445, agents={'a': 'one', 'b': 'two'})
        self.path.write_text(json.dumps(self.data))
        for p in (patch.dict(os.environ, IOC_PYTHON_CLIENTS=str(self.path)),
                  patch.object(handoff, '_activity', side_effect=lambda _: nullcontext(PARENT))):
            p.start()
            self.addCleanup(p.stop)

    def test_unavailable_or_blocked_never_calls_target(self):
        calls = Mock()

        @handoff.internal_agent('b')
        def target():
            calls()

        for reply, error in (((403, None), handoff.HandoffDenied), ((503, None), SetupError),
                             ((204, 'bad'), SetupError), ((200, RECEIPT), SetupError)):
            with agent('a'), patch.object(handoff, '_send', return_value=reply) as send:
                with self.assertRaises(error):
                    target()
                self.assertEqual(send.call_count, 1)
                self.assertEqual(current_agent(), 'a')
        calls.assert_not_called()

    def test_only_declared_distinct_agents(self):
        with patch.object(handoff, '_send') as send:
            for key in (None, 'b', 'unknown', 'a'):
                if key == 'a':
                    self.path.write_text(json.dumps(dict(self.data, internal_port=0)))
                with agent(key) if key else nullcontext(), self.assertRaises(SetupError):
                    handoff._authorize('b', PARENT)
            send.assert_not_called()

    async def test_one_decision_and_no_replay_after_failed_receipt(self):
        calls = []

        @handoff.internal_agent('b')
        async def target():
            calls.append(current_agent())
            await asyncio.sleep(0)
            return 42

        with agent('a'), patch.object(handoff, '_send', side_effect=[(204, RECEIPT), OSError()]) as send:
            with self.assertLogs(handoff.__name__, level='WARNING'):
                self.assertEqual(await target(), 42)
            self.assertEqual(calls, ['b'])
            self.assertEqual(current_agent(), 'a')
            self.assertEqual([c.args[1] for c in send.call_args_list], ['/authorize/b', '/finish/' + RECEIPT])
            self.assertEqual(send.call_args.args[2], {'Ioc-Outcome': 'completed'})

    def test_target_exception_is_preserved(self):
        @handoff.internal_agent('b')
        def target():
            self.assertEqual(current_agent(), 'b')
            raise LookupError

        with agent('a'), patch.object(handoff, '_send', return_value=(204, RECEIPT)) as send:
            with self.assertRaises(LookupError):
                target()
            self.assertEqual(send.call_args.args[2], {'Ioc-Outcome': 'attempted'})
            self.assertEqual(current_agent(), 'a')

    async def test_cancel_before_allow_does_not_execute(self):
        entered = threading.Event()
        resume = threading.Event()

        def authorize(*args):
            entered.set()
            resume.wait(3)
            return (204, RECEIPT)

        @handoff.internal_agent('b')
        async def target():
            self.fail('canceled target executed')

        with agent('a'), patch.object(handoff, '_send', side_effect=authorize) as send:
            task = asyncio.create_task(target())
            self.assertTrue(await asyncio.to_thread(entered.wait, 3))
            task.cancel()
            resume.set()
            with self.assertRaises(asyncio.CancelledError):
                await task
            self.assertEqual(send.call_args.args[2], {'Ioc-Outcome': 'canceled'})
            self.assertEqual(current_agent(), 'a')
