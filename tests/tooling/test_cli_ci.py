# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]


class CliCITest(unittest.TestCase):
    def test_package_matrix_gates_pr_merge_group_and_publication(self):
        ci = yaml.safe_load((ROOT / '.github/workflows/ci.yml').read_text())
        events = ci.get('on', ci.get(True))
        for event in ('pull_request', 'merge_group'):
            self.assertIn(event, events)
            self.assertFalse((events[event] or {}).get('paths'))
        jobs = ci['jobs']
        self.assertEqual(jobs['cli-package']['uses'], './.github/workflows/setup-cli.yml')
        self.assertNotIn('if', jobs['cli-package'])
        gate = jobs['cli-package-gate']
        self.assertEqual(gate['name'], 'CLI package')
        self.assertEqual(gate['needs'], 'cli-package')
        self.assertIn('always()', gate['if'])
        self.assertIn('cli-package-gate', jobs['publish']['needs'])
        self.assertIn('test "$PACKAGE_RESULT" = success', gate['steps'][0]['run'])
        package = yaml.safe_load((ROOT / '.github/workflows/setup-cli.yml').read_text())
        self.assertIn('workflow_call', package.get('on', package.get(True)))
        self.assertEqual(package['jobs']['package']['strategy']['matrix']['python'], ['3.10', '3.12', '3.13'])
