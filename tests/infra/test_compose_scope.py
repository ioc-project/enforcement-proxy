# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import tempfile
import unittest

from qualification.infra.config import Config
from ioc_proxy_cli.errors import SetupError
from qualification.infra.operations import dependency_steps


class ComposeScopeTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve()
        self.config = Config(self.root / 'setup.json', {
            'name': 'demo', 'infra': 'docker-compose',
            'proxy': {'project': 'shared'},
            'platform': {'mode': 'managed', 'compose_files': ['shared.yaml'],
                         'project_directory': '.', 'env_files': ['platform.env', 'demo.env'],
                         'profiles': ['demo-ce'], 'services': ['database', 'management']}})

    def test_shared_model_start_and_stop_select_only_owned_services(self):
        for stop in (False, True):
            with self.subTest(stop=stop):
                commands = [s['argv'] for s in dependency_steps(self.config, 'platform', stop=stop) if 'argv' in s]
                self.assertEqual(len(commands), 1)
                command = commands[0]
                self.assertEqual(command[-2:], ['database', 'management'])
                self.assertEqual(command[command.index('--project-directory') + 1], str(self.root))
                self.assertEqual([command[i + 1] for i, item in enumerate(command) if item == '--env-file'],
                                 [str(self.root / 'platform.env'), str(self.root / 'demo.env')])
                self.assertIn('--profile', command)

    def test_invalid_or_empty_service_scope_is_rejected(self):
        for services in ([], ['--all'], 'database', ['database', 'database']):
            with self.subTest(services=services):
                self.config.data['platform']['services'] = services
                with self.assertRaises(SetupError):
                    dependency_steps(self.config, 'platform')
