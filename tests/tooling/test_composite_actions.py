# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Validate composite metadata before expanding steps into workflow jobs."""
import copy
import importlib.util
from pathlib import Path
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]


class CompositeActionValidationTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec = importlib.util.spec_from_file_location('composite_lint', ROOT / 'scripts/ci/lint-composite-actions.py')
        cls.module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.module)

    def action(self, step):
        return {'runs': {'using': 'composite', 'steps': [step]}}

    def test_workflow_only_step_timeout_is_rejected_before_expansion(self):
        for step in ({'run': 'true', 'shell': 'bash'}, {'uses': 'actions/checkout@v4'}):
            with self.subTest(step=step):
                step = step | {'timeout-minutes': 3}
                with self.assertRaisesRegex(ValueError, 'action.yml: step 1.*timeout-minutes'):
                    self.module.validate_composite(Path('action.yml'), self.action(step))

    def test_valid_run_and_uses_steps_keep_runner_supported_fields(self):
        for step in (
            {'name': 'run', 'id': 'run', 'if': 'success()', 'run': 'true', 'shell': 'bash',
             'working-directory': '.', 'env': {'EXAMPLE': '1'}, 'continue-on-error': False},
            {'name': 'use', 'id': 'use', 'if': 'success()', 'uses': 'actions/checkout@v4',
             'with': {'fetch-depth': '1'}, 'env': {'EXAMPLE': '1'}, 'continue-on-error': False},
        ):
            with self.subTest(step=step):
                self.module.validate_composite(Path('action.yml'), self.action(step))

    def test_step_kinds_require_their_own_fields(self):
        for step in ({'run': 'true'}, {'run': 'true', 'shell': 'bash', 'with': {}},
                     {'uses': 'actions/checkout@v4', 'shell': 'bash'},
                     {'uses': 'actions/checkout@v4', 'working-directory': '.'},
                     {'run': 'true', 'uses': 'actions/checkout@v4', 'shell': 'bash'}, {}):
            with self.subTest(step=step), self.assertRaises(ValueError):
                self.module.validate_composite(Path('action.yml'), self.action(step))

    def test_validation_workflow_checks_original_composite_metadata(self):
        original = self.module.yaml.safe_load
        def inject_timeout(source):
            data = original(source)
            if data.get('runs', {}).get('using') == 'composite':
                data = copy.deepcopy(data)
                data['runs']['steps'][0]['timeout-minutes'] = 3
            return data
        with patch.object(self.module.yaml, 'safe_load', side_effect=inject_timeout):
            with self.assertRaisesRegex(ValueError, 'timeout-minutes'):
                self.module.validation_workflow()

    def test_checked_in_actions_pass_native_composite_validation(self):
        self.assertTrue(self.module.validation_workflow()['jobs'])
