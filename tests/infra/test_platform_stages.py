# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import unittest
from unittest.mock import patch
from pathlib import Path
from qualification.infra.config import Config
from ioc_proxy_cli.errors import SetupError
from qualification.infra.operations import dependency_steps


class PlatformStagesTest(unittest.TestCase):
    def setUp(self):
        self.config = Config(Path('/tmp/setup.json'), {'name': 'demo', 'infra': 'docker-compose',
            'proxy': {'project': 'demo'}, 'platform': {'mode': 'managed',
                'compose_files': ['platform.yaml'], 'services': ['database', 'init', 'api'],
                'stages': [{'action': 'up', 'services': ['database'], 'wait': True},
                           {'action': 'run', 'services': ['init']},
                           {'action': 'up', 'services': ['api'], 'wait': True}]}})

    def test_platform_jobs_finish_before_dependent_services_start(self):
        commands = [s['argv'] for s in dependency_steps(self.config, 'platform') if 'argv' in s]
        self.assertEqual([c[c.index('-f') + 2:] for c in commands], [
            ['up', '-d', '--no-build', '--wait', 'database'],
            ['run', '--rm', '-T', '--no-deps', 'init'],
            ['up', '-d', '--no-build', '--wait', 'api']])

    def test_stages_cannot_escape_declared_service_scope_or_run_shell_hooks(self):
        invalid = [{'action': 'run', 'services': ['foreign']},
                   {'action': 'exec', 'services': ['database'], 'command': 'sh'},
                   {'action': 'run', 'services': ['init', 'api']},
                   {'action': 'up', 'services': ['api'], 'wait': 'yes'}]
        for stage in invalid:
            with self.subTest(stage=stage):
                self.config.data['platform']['stages'] = [stage]
                with self.assertRaises(SetupError):
                    dependency_steps(self.config, 'platform')

    def test_ephemeral_job_can_declare_its_exact_container_name(self):
        self.config.data['platform']['stages'] = [
            {'action': 'run', 'services': ['init'], 'container_name': 'ioc-demo-init'}]
        commands = [s['argv'] for s in dependency_steps(self.config, 'platform') if 'argv' in s]
        self.assertEqual(commands[0][-7:],
                         ['run', '--rm', '-T', '--no-deps', '--name', 'ioc-demo-init', 'init'])

    def test_job_container_name_rejects_flags_paths_and_non_run_stages(self):
        for action, name in [('run', '--privileged'), ('run', 'other/name'), ('run', ''),
                             ('up', 'ioc-demo-init'), ('restart', 'ioc-demo-init')]:
            with self.subTest(action=action, name=name):
                self.config.data['platform']['stages'] = [
                    {'action': action, 'services': ['init'], 'container_name': name}]
                with self.assertRaises(SetupError):
                    dependency_steps(self.config, 'platform')

    def test_restart_is_restricted_to_owned_declared_services(self):
        from qualification.infra.operations import restart_platform_steps
        self.config.data['platform']['restart_services'] = ['api']
        command = restart_platform_steps(self.config)[0]['argv']
        self.assertEqual(command[-3:], ['restart', '--no-deps', 'api'])
        self.config.data['platform']['restart_services'] = ['foreign']
        with self.assertRaises(SetupError):
            restart_platform_steps(self.config)

    def test_missing_upstream_init_service_fails_before_any_start(self):
        from qualification.infra.api import Setup
        self.config.data.update(schema_version=1, adapter='envoy', mas={'mode': 'existing'}, ce={'mode': 'none'})
        with patch('qualification.infra.operations.execute', return_value='database\napi\n') as execute:
            with self.assertRaisesRegex(SetupError, 'init'):
                Setup(self.config)._step({'operation': 'prepare-platform'})
        self.assertEqual(execute.call_args.args[0][-2:], ['config', '--services'])
