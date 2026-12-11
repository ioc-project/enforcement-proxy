# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from contextlib import ExitStack
import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch

from ioc_proxy_cli.config import Config
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli import native_runtime


class NativeRuntimeTest(unittest.TestCase):
    def setUp(self):
        self.patches = ExitStack()
        self.addCleanup(self.patches.close)
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.owner = self.root / 'owner.env'
        self.state = self.root / 'native-state'
        self.compose = self.root / 'application.yaml'
        self.compose.write_text('services: {planner: {image: planner:test}}\n')
        self.identity = self.root / 'identities.json'
        self.identity.write_text(json.dumps({'workspace': 'default', 'mas_id': 'mas', 'workloads': [
            {'workload_ref': 'compose:demo/service:planner', 'kind': 'agent', 'agent_id': 'planner'}]}))
        self.owner.write_text(f'RUNTIME_ADAPTER=envoy\nRUNTIME_STATE_DIRECTORY={self.state}\n'
                              f'RUNTIME_IDENTITY_FILE={self.identity}\nCOMPOSE_PROJECT_NAME=demo\n'
                              f'COMPOSE_FILE={self.compose}\nAI_GATEWAY_API_KEY=keep-private\n')
        self.config = Config(self.root / 'setup.json', {'schema_version': 1, 'name': 'demo-cli',
            'adapter': 'envoy', 'infra': 'docker-compose', 'state_directory': str(self.root / 'cli'),
            'platform': {'mode': 'external'}, 'mas': {'mode': 'existing', 'identity_file': str(self.identity)},
            'ce': {'mode': 'none'}, 'proxy': {'project': 'demo', 'compose_files': [str(self.compose)],
                'native_environment_file': str(self.owner), 'native_state_directory': str(self.state)}})
        self.execute = self.patches.enter_context(patch('ioc_proxy_cli.native_runtime.operations.execute', return_value=''))
        self.engine = self.patches.enter_context(patch('ioc_proxy_cli.native_runtime.operations.docker_engine_id', return_value='engine-a'))
        self.patches.enter_context(patch('ioc_proxy_cli.native_runtime.verify'))

    def legacy(self):
        self.state.mkdir()
        (self.state / 'native-controller.json').write_text('{}')
        expected, _ = native_runtime._inputs(self.config, 'status')
        reader = Mock()
        reader.locator = {'engine_id': 'engine-a', 'scope': hashlib.sha256(
            ('engine-a\0' + str(self.state)).encode()).hexdigest(), 'container': 'original-controller'}
        reader.manifest.return_value = {'version': 1, 'deployments': [{key: expected[key]
            for key in ('project', 'project_directory', 'environment_file', 'installation')}]}
        reader.manifest.return_value['deployments'][0]['invocation_directory'] = str(self.root)
        self.patches.enter_context(patch('ioc_proxy_cli.native_runtime._reader', return_value=reader))
        return reader

    def test_new_enrollment_preserves_owner_paths_and_derived_installation(self):
        before = self.owner.read_bytes(), self.identity.read_bytes()
        native_runtime.run(self.config, 'proxy-up')
        call = self.execute.call_args
        self.assertEqual(call.args[0][-1], 'up')
        self.assertEqual(call.kwargs['environment']['RUNTIME_ENV'], str(self.owner))
        self.assertEqual(call.kwargs['environment']['RUNTIME_STATE_DIRECTORY'], str(self.state))
        self.assertEqual(call.kwargs['environment']['DEV_BUILD'], 'false')
        self.assertNotIn('RUNTIME_INSTALLATION_ID', call.kwargs['environment'])
        self.assertEqual(before, (self.owner.read_bytes(), self.identity.read_bytes()))
        receipt = json.loads((self.config.state / 'native-installation.json').read_text())
        self.assertTrue(receipt['installation'].startswith('compose-'))
        self.assertEqual(receipt['docker_engine_id'], 'engine-a')
        self.assertFalse((self.state / 'native-controller.json').exists())

    def test_exact_legacy_enrollment_can_retire_without_identity(self):
        reader = self.legacy()
        self.identity.unlink()
        native_runtime.run(self.config, 'proxy-down')
        reader.manifest.assert_called_once()
        self.assertEqual(self.execute.call_args.args[0][-1], 'down')
        self.assertTrue((self.config.state / 'native-installation.json').is_file())

    def test_foreign_owner_or_installation_cannot_be_adopted(self):
        reader = self.legacy()
        for field in ('environment_file', 'project_directory', 'installation'):
            with self.subTest(field=field):
                entry = reader.manifest.return_value['deployments'][0]
                before = entry[field]
                entry[field] = 'foreign'
                with self.assertRaisesRegex(SetupError, 'another owner'):
                    native_runtime.run(self.config, 'proxy-up')
                entry[field] = before
                self.execute.assert_not_called()
        self.assertFalse((self.config.state / 'native-installation.json').exists())

    def test_selected_engine_cannot_differ_from_legacy_locator(self):
        self.legacy()
        self.engine.return_value = 'engine-b'
        with self.assertRaisesRegex(SetupError, 'different Docker engine'):
            native_runtime.run(self.config, 'proxy-up')
        self.execute.assert_not_called()

    def test_receipt_blocks_retargeted_engine_before_native_access(self):
        native_runtime.run(self.config, 'proxy-up')
        self.execute.reset_mock()
        self.engine.return_value = 'engine-b'
        with patch('ioc_proxy_cli.native_runtime._reader') as reader:
            with self.assertRaisesRegex(SetupError, 'different Docker engine'):
                native_runtime.run(self.config, 'proxy-down')
            reader.assert_not_called()
        self.execute.assert_not_called()

    def test_preview_has_no_native_reads_or_writes(self):
        result = native_runtime.run(self.config, 'proxy-up', dry_run=True)
        self.assertEqual(result['steps'][0]['environment_file'], str(self.owner))
        self.engine.assert_not_called()
        self.execute.assert_not_called()
        self.assertFalse(self.config.state.exists())

    def test_scope_mismatch_fails_before_native_commands(self):
        for field, value in (('project', 'foreign'), ('native_state_directory', str(self.root / 'other')),
                             ('compose_files', [str(self.root / 'other.yaml')])):
            with self.subTest(field=field):
                original = self.config.data['proxy'][field]
                self.config.data['proxy'][field] = value
                with self.assertRaises(SetupError):
                    native_runtime.run(self.config, 'proxy-up')
                self.config.data['proxy'][field] = original
                self.engine.assert_not_called()
                self.execute.assert_not_called()

    def test_missing_owner_recovery_requires_prior_receipt(self):
        native_runtime.run(self.config, 'proxy-up')
        self.owner.unlink()
        self.identity.unlink()
        native_runtime.run(self.config, 'proxy-down')
        self.assertEqual(self.execute.call_args.kwargs['environment']['RUNTIME_ENV'], str(self.owner))
        (self.config.state / 'native-installation.json').unlink()
        with self.assertRaisesRegex(SetupError, 'owner environment is missing'):
            native_runtime.run(self.config, 'proxy-down')

    def test_status_preserves_native_shape_without_claiming_ownership(self):
        value = {'deployments': [{'project': 'demo', 'active': False}], 'controller_running': False}
        self.execute.return_value = json.dumps(value)
        self.assertEqual(native_runtime.run(self.config, 'status'), value)
        self.assertFalse((self.config.state / 'native-installation.json').exists())

    def test_logs_are_bounded_and_require_owned_controller(self):
        self.legacy()
        self.execute.return_value = 'redacted log'
        self.assertEqual(native_runtime.run(self.config, 'logs', tail=20)['logs'], 'redacted log')
        self.assertEqual(self.execute.call_args.args[0], ['docker', 'logs', '--tail', '20', 'original-controller'])

    def test_legacy_invocation_directory_preserves_relative_environment_resolution(self):
        reader = self.legacy()
        original = self.root / 'original-invocation'
        original.mkdir()
        (original / 'application.env').write_text('APP_SETTING=preserved\n')
        self.owner.write_text(self.owner.read_text() + 'COMPOSE_ENV_FILES=application.env\n')
        reader.manifest.return_value['deployments'][0].update(
            invocation_directory=str(original), env_files=[str(original / 'application.env')])
        native_runtime.run(self.config, 'proxy-up')
        self.assertEqual(self.execute.call_args.kwargs['cwd'], str(original))
        receipt = json.loads((self.config.state / 'native-installation.json').read_text())
        self.assertEqual(receipt['invocation_directory'], str(original))
        native_runtime.run(self.config, 'proxy-up')
        self.assertEqual(self.execute.call_args.kwargs['cwd'], str(original))

    def test_retirement_after_source_directory_loss_uses_recorded_scope(self):
        reader = self.legacy()
        original = self.root / 'original-invocation'
        original.mkdir()
        reader.manifest.return_value['deployments'][0]['invocation_directory'] = str(original)
        native_runtime.run(self.config, 'proxy-up')
        original.rmdir()
        self.owner.unlink()
        self.identity.unlink()
        native_runtime.run(self.config, 'proxy-down')
        self.assertEqual(self.execute.call_args.kwargs['cwd'], str(self.config.state))
        self.assertEqual(self.execute.call_args.kwargs['environment']['COMPOSE_FILE'], str(self.compose))


if __name__ == '__main__':
    unittest.main()
