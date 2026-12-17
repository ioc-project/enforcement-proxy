# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Support published native NOA span names without weakening execution evidence."""
import importlib.util
from pathlib import Path
import unittest

SOURCE = Path(__file__).resolve().parents[2] / 'qualification/docker-compose/noa/verification/native_execution.py'
spec = importlib.util.spec_from_file_location('native_execution_contract', SOURCE)
native = importlib.util.module_from_spec(spec)
spec.loader.exec_module(native)


def span(name, service='noa-trip-planner-mas', status='Unset'):
    return {'SpanName': name, 'ServiceName': service, 'StatusCode': status}


class NativeExecutionTest(unittest.TestCase):
    def test_accepts_exact_legacy_and_published_specialist_names(self):
        for names in (['schedule_agent.agent', 'itinerary_agent.agent', 'concierge_agent.agent'],
                      ['Schedule Agent.agent', 'Itinerary Agent.agent', 'Concierge Agent.agent']):
            rows = [span(name) for name in names] + [span('ChatOpenAI.chat'),
                    span('read_schedule_document.tool', 'noa-trip-planner-mcp')]
            native.validate_native_execution(rows)
            for index in range(len(rows)):
                with self.subTest(names=names, missing=index):
                    with self.assertRaises(AssertionError):
                        native.validate_native_execution(rows[:index] + rows[index + 1:])
            for field, value in (('StatusCode', 'Error'), ('ServiceName', 'unrelated')):
                altered = [dict(row) for row in rows]
                altered[0][field] = value
                with self.assertRaises(AssertionError):
                    native.validate_native_execution(altered)


if __name__ == '__main__':
    unittest.main()
