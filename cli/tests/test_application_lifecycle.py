# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from ioc_proxy_cli import Setup
from ioc_proxy_cli.errors import SetupError


class ApplicationLifecycleTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name) / 'ioc.yaml'
        self.source = dict(version=2, name='sample', proxy=dict(adapter='envoy'),
                           runtime=dict(type='docker-compose', lifecycle='application', launcher='sample-launcher'),
                           mas=dict(mode='existing'))
        self.path.write_text(json.dumps(self.source))

    @patch('ioc_proxy_cli.application.metadata.entry_points')
    def test_requires_one_installed_launcher(self, entries):
        for matches in ([], [object(), object()]):
            entries.return_value = matches
            with self.assertRaisesRegex(SetupError, 'exactly one'):
                Setup(self.path).up()
            entries.assert_called_with(group='ioc_proxy_cli.launchers', name='sample-launcher')

    def test_invalid_inputs_never_load_a_launcher(self):
        for section, key, value in [('runtime', 'launcher', './run'), ('runtime', 'command', ['bash']),
                                    ('runtime', 'type', 'python'), ('proxy', 'adapter', 'unknown'),
                                    ('mas', 'mode', 'unknown')]:
            with self.subTest(key=key):
                updated = json.loads(json.dumps(self.source))
                updated[section][key] = value
                self.path.write_text(json.dumps(updated))
                with self.assertRaises(SetupError):
                    Setup(self.path)

    @patch('ioc_proxy_cli.application.metadata.entry_points')
    def test_unsupported_options_cannot_silently_change_execution(self, entries):
        setup = Setup(self.path)
        for operation in (lambda: setup.up(recover_mas_id='abc'), lambda: setup.plan('proxy-up'),
                          lambda: setup.down(expected_source_file='file'), lambda: setup.doctor(live=True),
                          lambda: setup.run('register')):
            with self.assertRaises(SetupError):
                operation()
        entries.assert_not_called()
