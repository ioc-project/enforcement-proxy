# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from ioc_scaling.cli import main
from ioc_scaling.config import Config
from ioc_scaling.errors import SetupError

SOURCE = Path(__file__).parent / 'fixtures/noa-source'


class ProfileTest(unittest.TestCase):
    def test_noa_init_has_complete_native_inputs_without_manual_template_edits(self):
        from ioc_scaling.profiles import initialize_profile, ProfileSetup
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            env = root / 'owner.env'
            original = "AI_GATEWAY_BASE_URL='https://gateway.example/v1'\nAI_GATEWAY_API_KEY='secret-not-in-output'\nNOA_LLM_MODEL=azure/gpt-4o\n"
            env.write_text(original)
            for adapter in ('envoy', 'shadi'):
                for infra in ('docker-compose', 'kubernetes'):
                    path = root / (adapter + '-' + infra + '.yaml')
                    result = initialize_profile(path, profile='noa', source=SOURCE, env_file=env,
                                                adapter=adapter, infra=infra, images='pull', build=False,
                                                context='ioc-noa-package-test')
                    config = Config.load(path)
                    self.assertEqual(config.data['application']['profile'], 'noa')
                    self.assertEqual(config.data['mas']['mode'], 'register')
                    plan = ProfileSetup(config).plan()
                    self.assertEqual(plan['adapter'], adapter)
                    self.assertIn('activate', [step['phase'] for step in plan['steps']])
                    self.assertNotIn('secret-not-in-output', json.dumps(result) + json.dumps(plan) + path.read_text())
                    self.assertFalse(config.state.exists())
            self.assertEqual(env.read_text(), original)

    def test_existing_identity_does_not_plan_registration(self):
        from ioc_scaling.profiles import initialize_profile, ProfileSetup
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'setup.yaml'
            identity = Path(tmp) / 'identities.yaml'
            identity.write_text('mas_id: registered\nworkloads: []\n')
            initialize_profile(path, profile='noa', source=SOURCE, adapter='envoy', infra='docker-compose',
                               identity_file=identity, platform='external', ce='none')
            plan = ProfileSetup(Config.load(path)).plan()
            phases = [s['phase'] for s in plan['steps']]
            self.assertNotIn('register', phases)
            self.assertNotIn('platform', phases)
            self.assertNotIn('ce', phases)

    def test_incompatible_profile_and_missing_source_fail_before_writes(self):
        from ioc_scaling.profiles import initialize_profile
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'setup.yaml'
            with self.assertRaises(SetupError):
                initialize_profile(path, profile='noa', source=tmp, adapter='envoy', infra='docker-compose')
            self.assertEqual(list(Path(tmp).iterdir()), [])


if __name__ == '__main__':
    unittest.main()

class ProfileCLITest(unittest.TestCase):
    def test_init_accepts_profile_and_native_inputs(self):
        import contextlib
        import io
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'setup.yaml'
            output = io.StringIO()
            with contextlib.redirect_stdout(output):
                code = main(['init', '--json', '--non-interactive', '--config', str(path), '--profile', 'noa',
                             '--source', str(SOURCE), '--adapter', 'shadi', '--infra', 'kubernetes', '--no-build'])
            self.assertEqual(code, 0, output.getvalue())
            data = json.loads(output.getvalue())['data']
            self.assertEqual(data['profile'], 'noa')
            self.assertIn('AI_GATEWAY_API_KEY', data['missing_inputs'])
            output = io.StringIO()
            with contextlib.redirect_stdout(output):
                code = main(['--json', '--config', str(path), 'plan'])
            self.assertEqual(code, 0, output.getvalue())
            self.assertEqual(json.loads(output.getvalue())['data']['profile'], 'noa')

    def test_profile_wizard_only_requests_missing_credentials(self):
        from ioc_scaling.interactive import wizard
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / 'owner.env'
            env.write_text('AI_GATEWAY_BASE_URL=https://gateway.test/v1\nAI_GATEWAY_API_KEY=private\nNOA_LLM_MODEL=model\n')
            options = {'profile': 'noa', 'source': str(SOURCE), 'env_file': str(env), 'name': 'noa', 'adapter': 'envoy',
                       'infra': 'docker-compose', 'platform': 'managed', 'mas': 'register', 'ce': 'demo', 'images': 'pull'}
            with patch('ioc_scaling.interactive.choose', side_effect=AssertionError('unexpected selection')), patch('ioc_scaling.interactive.ask_value', side_effect=AssertionError('unexpected field')):
                result = wizard(options)
            self.assertEqual(result['profile'], 'noa')
            self.assertNotIn('input_values', result)
