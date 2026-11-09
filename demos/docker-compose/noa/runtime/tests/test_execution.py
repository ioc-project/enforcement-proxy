# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Execution receipts distinguish real work from readiness and HTTP handling."""
from types import SimpleNamespace
import unittest

from noa_demo.execution import instrument


class ExecutionTest(unittest.IsolatedAsyncioTestCase):
    async def test_only_actual_application_functions_increment_receipts_including_errors(self):
        class App:
            def __init__(self):
                self.routes = {}
            def get(self, path):
                def register(call):
                    self.routes[path] = call
                    return call
                return register
        class Specialist:
            async def answer(self, fail=False):
                if fail:
                    raise RuntimeError("upstream application failed")
                return "native answer"
        async def ask_question():
            return "native coordinator answer"
        app, coordinator = App(), SimpleNamespace(ask_question=ask_question)
        instrument(app, Specialist, coordinator=coordinator)
        snapshot = app.routes['/execution-count']
        initial = snapshot()
        self.assertEqual(initial['count'], 0)
        self.assertEqual(snapshot(), initial)
        self.assertEqual(await Specialist().answer(), "native answer")
        self.assertEqual(await coordinator.ask_question(), "native coordinator answer")
        with self.assertRaisesRegex(RuntimeError, "upstream application failed"):
            await Specialist().answer(fail=True)
        self.assertEqual(snapshot(), dict(initial, count=3))
