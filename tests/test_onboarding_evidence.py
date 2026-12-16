# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""The onboarding evidence report must reject partial and duplicated campaigns."""
import json
from pathlib import Path
import tempfile
import unittest
import uuid

from scripts.integration.python_cf_live.report import EXPECTED, render


class OnboardingEvidence(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        for profile, scenarios in EXPECTED.items():
            runs = {}
            for case, (allow, block) in scenarios.items():
                runs[case] = [dict(traces=[uuid.uuid4().hex], allow=allow, block=block)]
            (self.root / (profile + '.json')).write_text(json.dumps(runs))

    def test_complete_and_partial_reports(self):
        render(self.root)
        result = json.loads((self.root / 'matrix.json').read_text())
        self.assertEqual(len(result['scenarios']), 11)
        for row in result['scenarios'].values():
            self.assertEqual(len(row['checks']), 8)
            self.assertIn(row['evidence'], result['evidence'])
        (self.root / 'examples.json').unlink()
        with self.assertRaises(FileNotFoundError):
            render(self.root)
        self.assertFalse((self.root / 'matrix.json').exists())
        self.assertFalse((self.root / 'matrix.md').exists())

    def test_incomplete_decisions_or_reused_traces(self):
        file = self.root / 'examples.json'
        original = file.read_text()
        for field, value in (('block', 0), ('traces', []), ('traces', ['invalid']),
                             ('traces', json.loads(original)['single'][0]['traces'])):
            runs = json.loads(original)
            runs['app'][0][field] = value
            file.write_text(json.dumps(runs))
            with self.subTest(field=field, value=value), self.assertRaises(ValueError):
                render(self.root)
