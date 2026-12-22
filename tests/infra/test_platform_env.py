# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from qualification.infra.api import Setup
from qualification.infra.config import Config
from ioc_proxy_cli.config import document, initialize
from ioc_proxy_cli.errors import SetupError
from qualification.infra.platform import prepare
from ioc_proxy_cli.state import save, write_private


class PlatformEnvTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        root = Path(directory.name)
        initialize(root / 'setup.yaml', 'envoy', 'kubernetes', name='travel',
                   cf_address='cfn:9003', context='test-cluster', cluster_provider='minikube')
        self.config = Config.load(root / 'setup.yaml')
        self.config.data['platform'].update(mode='managed', env_file='platform.env')
        save(self.config.identity_path, {'workspace': 'default', 'mas_id': 'mas-1', 'workloads': [
            {'workload_ref': 'kubernetes:travel/Deployment:planner', 'kind': 'agent', 'agent_id': 'agent-1'}]})
        self.env = self.config.resolve(self.config.data['platform']['env_file'])
        write_private(self.env, 'OPENAI_API_KEY=provider-credential\n')
        self.setup = Setup(self.config)

    def test_missing_environment_fails_doctor_and_start_before_any_mutation(self):
        self.env.unlink()
        with patch('ioc_proxy_cli.api.shutil.which', return_value='/mock/tool'), \
             patch('qualification.infra.operations.execute') as execute:
            diagnostics = self.setup.doctor()
            self.assertFalse(diagnostics['ready'])
            check = next(check for check in diagnostics['checks'] if check['name'] == 'installation_inputs')
            self.assertFalse(check['ok'])
            self.assertIn('platform.env_file', check['message'])
            for action in ('up', 'platform-up'):
                for dry_run in (True, False):
                    with self.subTest(action=action, dry_run=dry_run):
                        with self.assertRaisesRegex(SetupError, 'platform.env_file'):
                            self.setup.run(action, dry_run=dry_run)
            execute.assert_not_called()
        self.assertFalse(self.config.state.exists())

    def test_direct_preparation_requires_environment_before_creating_secrets(self):
        self.env.unlink()
        with self.assertRaisesRegex(SetupError, 'platform.env_file'):
            prepare(self.config)
        self.assertFalse(self.config.state.exists())

    def test_lost_environment_preserves_provider_credentials_and_never_updates_secret(self):
        prepare(self.config)
        self.assertEqual(document(self.config.state / 'platform-secret.yaml')['stringData']['OPENAI_API_KEY'],
                         'provider-credential')
        self.env.unlink()
        before = {path: path.read_bytes() for path in self.config.state.rglob('*') if path.is_file()}
        with patch('qualification.infra.operations.execute', side_effect=AssertionError('native command before validation')) as execute:
            for action in ('up', 'platform-up'):
                with self.subTest(action=action), self.assertRaisesRegex(SetupError, 'platform.env_file'):
                    self.setup.run(action)
            with self.assertRaisesRegex(SetupError, 'platform.env_file'):
                prepare(self.config)
            execute.assert_not_called()
        self.assertEqual(before, {path: path.read_bytes() for path in self.config.state.rglob('*') if path.is_file()})

    def test_missing_path_setting_is_a_validation_error(self):
        del self.config.data['platform']['env_file']
        with self.assertRaisesRegex(SetupError, 'platform.env_file'):
            self.setup.plan('platform-up')
        with self.assertRaisesRegex(SetupError, 'platform.env_file'):
            prepare(self.config)

    def test_present_empty_environment_is_valid_and_stop_does_not_need_it(self):
        write_private(self.env, '')
        self.setup.plan('platform-up')
        prepare(self.config)
        self.env.unlink()
        self.setup._ownership('up')
        with patch('qualification.infra.operations.execute') as execute:
            self.setup.run('platform-stop')
        self.assertIn('scale', execute.call_args.args[0])

    def test_external_platform_does_not_require_environment(self):
        self.config.data['platform'].update(mode='external', bind_workspace=False)
        self.env.unlink()
        with patch('ioc_proxy_cli.api.shutil.which', return_value='/mock/tool'):
            self.assertTrue(self.setup.doctor()['ready'])


if __name__ == '__main__':
    unittest.main()
