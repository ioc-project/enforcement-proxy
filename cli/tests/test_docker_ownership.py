# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from ioc_proxy_cli.api import PLAN_ACTIONS, Setup
from ioc_proxy_cli.config import Config, document, initialize
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.state import save, write_private


class DockerOwnershipTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        root = Path(directory.name)
        initialize(root / 'setup.yaml', 'envoy', 'docker-compose', name='travel', platform='managed')
        self.config = Config.load(root / 'setup.yaml')
        self.config.data['platform'].update(services=['ioc-scale-cfn-svc'], restart_services=['ioc-scale-cfn-svc'])
        self.config.data['ce'] = {'mode': 'custom', 'compose_files': ['compose.yaml'], 'service': 'ce'}
        write_private(root / 'compose.yaml', 'services: {ce: {image: ce:test}, planner: {image: planner:test}}\n')
        save(self.config.identity_path, {'workspace': 'default', 'mas_id': 'mas-1', 'workloads': [
            {'workload_ref': 'compose:travel/service:planner', 'kind': 'agent', 'agent_id': 'agent-1'}]})
        self.setup = Setup(self.config)
        self.receipt = self.config.state / 'installation.json'

    def own(self):
        with patch('ioc_proxy_cli.operations.execute', return_value='engine-a\n'):
            self.setup._ownership('up')

    def test_receipt_records_actual_engine_and_accepts_aliases_for_that_engine(self):
        with patch.dict(os.environ, {'DOCKER_CONTEXT': 'first-alias'}):
            self.own()
        self.assertEqual(document(self.receipt)['docker_engine_id'], 'engine-a')
        before = self.receipt.read_bytes()
        with patch.dict(os.environ, {'DOCKER_CONTEXT': 'another-alias'}), \
             patch('ioc_proxy_cli.operations.execute', return_value='engine-a\n') as execute, \
             patch.object(self.setup, '_step') as step:
            self.setup.run('platform-stop')
        self.assertEqual(execute.call_args.args[0], ['docker', 'info', '--format', '{{.ID}}'])
        self.assertEqual(execute.call_args.kwargs['environment']['DOCKER_CONTEXT'], 'another-alias')
        self.assertTrue(step.called)
        self.assertEqual(self.receipt.read_bytes(), before)

    def test_changed_context_or_host_cannot_mutate_another_engine(self):
        self.own()
        before = self.receipt.read_bytes()
        for selector in ('DOCKER_CONTEXT', 'DOCKER_HOST'):
            with self.subTest(selector=selector), patch.dict(os.environ, {selector: 'other-engine'}), \
                 patch('ioc_proxy_cli.operations.execute', return_value='engine-b\n') as execute, \
                 patch.object(self.setup, '_step') as step:
                with self.assertRaisesRegex(SetupError, 'scope'):
                    self.setup.run('platform-stop')
                step.assert_not_called()
                self.assertEqual(execute.call_args.kwargs['environment'][selector], 'other-engine')
        self.assertEqual(self.receipt.read_bytes(), before)

    def test_same_selector_retargeted_to_another_engine_blocks_all_lifecycle_actions(self):
        self.own()
        for action in PLAN_ACTIONS:
            with self.subTest(action=action), \
                 patch('ioc_proxy_cli.operations.execute', return_value='engine-b\n'), \
                 patch.object(self.setup, '_step') as step:
                expected = 'Kubernetes' if action in ('enroll', 'retire', 'apply-platform') else 'scope'
                with self.assertRaisesRegex(SetupError, expected):
                    self.setup.run(action)
                step.assert_not_called()

    def test_invalid_or_unavailable_engine_never_creates_receipt_or_runs_steps(self):
        for output in ('', '\n', '<no value>\n', 'two engine ids\n', 'engine-a\nengine-b\n', '\x00', 'x' * 257):
            with self.subTest(output=output), patch('ioc_proxy_cli.operations.execute', return_value=output), \
                 patch.object(self.setup, '_step') as step:
                with self.assertRaisesRegex(SetupError, 'engine identity'):
                    self.setup.run('platform-up')
                step.assert_not_called()
                self.assertFalse(self.receipt.exists())
        with patch('ioc_proxy_cli.operations.execute', side_effect=SetupError('Docker unavailable', 'native_command')), \
             patch.object(self.setup, '_step') as step:
            with self.assertRaisesRegex(SetupError, 'unavailable'):
                self.setup.run('platform-up')
            step.assert_not_called()
            self.assertFalse(self.receipt.exists())

    def test_legacy_receipt_is_not_automatically_adopted(self):
        self.own()
        legacy = document(self.receipt)
        legacy.pop('docker_engine_id', None)
        save(self.receipt, legacy)
        before = self.receipt.read_bytes()
        for action in ('up', 'down', 'platform-up', 'platform-stop', 'ce-up'):
            with self.subTest(action=action), patch('ioc_proxy_cli.operations.execute') as execute, \
                 patch.object(self.setup, '_step') as step:
                with self.assertRaisesRegex(SetupError, 'legacy.*engine identity'):
                    self.setup.run(action)
                execute.assert_not_called()
                step.assert_not_called()
                self.assertEqual(self.receipt.read_bytes(), before)

    def test_previews_and_doctor_never_query_docker_or_write_state(self):
        with patch('subprocess.run', side_effect=AssertionError('native command in preview')), \
             patch('urllib.request.OpenerDirector.open', side_effect=AssertionError('network in preview')), \
             patch('ioc_proxy_cli.api.shutil.which', return_value='/mock/tool'):
            for action in PLAN_ACTIONS:
                if action in ('enroll', 'retire', 'apply-platform'):
                    with self.assertRaisesRegex(SetupError, 'Kubernetes'):
                        self.setup.run(action, dry_run=True)
                    continue
                self.setup.run(action, dry_run=True)
                self.setup.plan(action)
            self.assertTrue(self.setup.doctor()['ready'])
        self.assertFalse(self.config.state.exists())


if __name__ == '__main__':
    unittest.main()
