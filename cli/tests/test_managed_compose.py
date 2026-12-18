# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.management import Management
from ioc_proxy_cli import operations
from ioc_proxy_cli.managed_compose import PASSWORDS, TEMPLATE, isolate_environment


class ManagedCompose(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name).resolve() / 'ioc.yaml'
        self.path.with_name('compose.yaml').write_text('services: {planner: {image: planner}}')
        self.source = dict(version=2, name='travel', runtime=dict(type='docker-compose', file='compose.yaml'),
                           platform=dict(mode='managed'), ce=dict(mode='managed', type='template'),
                           mas=dict(mode='register'), agents=[dict(name='Planner', service='planner')])
        env = patch.dict(os.environ, {}, clear=True)
        env.start()
        self.addCleanup(env.stop)

    def setup_for(self, **changes):
        self.path.write_text(yaml.safe_dump(dict(self.source, **changes)))
        return Setup(self.path)

    def test_offline_preview_and_retirement_boundaries(self):
        setup = self.setup_for()
        with patch.object(operations, 'execute', side_effect=AssertionError):
            steps = setup.run('up', dry_run=True)['steps']
            self.assertEqual([s['operation'] for s in steps if 'operation' in s],
                             ['prepare-platform', 'wait-platform', 'bind-workspace', 'register',
                              'prepare-ce', 'associate-ce', 'prepare-runtime'])
            self.assertEqual([s['component'] for s in steps if 'argv' in s], ['platform', 'ce', 'proxy'])
            self.assertNotIn('platform', [s['component'] for s in setup.plan('down')['steps']])
            self.assertEqual(setup.plan('platform-stop')['steps'][0]['argv'][-1], 'stop')
        self.assertFalse(setup.config.state.exists())
        self.assertEqual(setup.config.inline_environment['CF_ENFORCEMENT_ALLOW_PLAINTEXT'], 'true')

    def test_external_is_still_default_and_never_manages_dependencies(self):
        self.source.pop('platform')
        self.source.pop('ce')
        os.environ.update(IOC_CF_ENFORCEMENT_ADDRESS='remote:9003', IOC_CF_MANAGEMENT_URL='https://remote',
                          IOC_PROXY_CLI_TOKEN='external')
        implicit = self.setup_for(fabric={'cfn_name': 'remote'})
        explicit = self.setup_for(platform={'mode': 'external'}, fabric={'cfn_name': 'remote'})
        self.assertEqual(implicit.plan(), explicit.plan())
        self.assertEqual(Management.for_config(explicit.config).token, 'external')
        self.assertEqual([s['component'] for s in explicit.plan()['steps']], ['mas', 'proxy', 'proxy'])
        with self.assertRaisesRegex(SetupError, 'externally managed'):
            explicit.plan('platform-stop')

    def test_incompatible_combinations(self):
        for bad in [dict(platform={'mode': 'auto'}), dict(platform={'mode': 'managed', 'timeout': -1}),
                    dict(fabric={}), dict(ce=None), dict(ce={'address': 'ce:50051'}),
                    dict(ce={'mode': 'managed', 'type': 'template', 'decision': 'ignore'}),
                    dict(proxy={'environment': {'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'false'}}),
                    dict(mas={'mode': 'existing', 'id': 'id'}, agents=[{'service': 'planner', 'id': 'agent'}])]:
            with self.subTest(bad=bad), self.assertRaises(SetupError):
                self.setup_for(**bad)

    @patch.object(operations, 'docker_engine_id', return_value='desktop')
    def test_durable_credentials_and_isolation(self, _):
        os.environ.update(IOC_CF_MANAGEMENT_URL='http://external', IOC_PROXY_CLI_TOKEN='secret',
                          IOC_SCALE_DB_PASSWORD='foreign', COMPOSE_REMOVE_ORPHANS='true')
        setup = self.setup_for()
        config = setup.config
        self.assertIsNone(Management.for_config(config).token)
        self.assertEqual(Management.for_config(config).base, 'http://127.0.0.1:9000')
        with patch.object(operations, 'execute', return_value='old-volume'):
            with self.assertRaisesRegex(SetupError, 'without an installation receipt'):
                setup._ownership('up')
        path = config.state / 'platform.env'
        self.assertFalse(path.exists())
        with patch.object(operations, 'execute', return_value=''):
            setup._ownership('up')
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        original = path.read_bytes()
        values = operations.literal_env(path)
        self.assertEqual(len({values[key] for key in PASSWORDS}), len(PASSWORDS))
        self.assertNotIn(b'foreign', original)
        env = dict(os.environ)
        isolate_environment(config, env)
        self.assertNotIn('IOC_SCALE_DB_PASSWORD', env)
        self.assertEqual(env['COMPOSE_REMOVE_ORPHANS'], 'false')
        setup._ownership('up')
        setup.plan()
        self.assertEqual(original, path.read_bytes())
        other = self.setup_for(platform={'mode': 'external'}, fabric={'cfn_name': 'remote', 'enforcement_address': 'remote:9003'},
                               ce={'address': 'ce:50051'})
        with self.assertRaisesRegex(SetupError, 'scope differs'):
            other._ownership('up')
        path.unlink()
        with self.assertRaisesRegex(SetupError, 'restore'):
            setup.plan()
        self.assertFalse(path.exists())

    def test_template_policy_and_private_port(self):
        for decision in ('allow', 'deny'):
            setup = self.setup_for(ce={'mode': 'managed', 'type': 'template', 'decision': decision})
            operations.prepare_ce(setup.config, {})
            ce = yaml.safe_load((setup.config.state / 'ce-compose.yaml').read_text())['services'][TEMPLATE]
            self.assertEqual(ce['environment']['TEMPLATE_CE_DECISION'], decision)
            self.assertEqual(ce['ports'], ['127.0.0.1:8082:8082'])

    @patch('ioc_proxy_cli.managed_compose.time.sleep')
    @patch.object(operations, 'execute')
    def test_reconcile_only_partial_platform_start(self, execute, sleep):
        setup = self.setup_for()
        step = next(s for s in setup.plan()['steps'] if s['component'] == 'platform' and 'argv' in s)
        with patch('ioc_proxy_cli.managed_compose.isolate_environment'):
            execute.side_effect = [SetupError('interrupted', 'native_command'), '']
            setup._step(step)
            self.assertEqual([c.args[0] for c in execute.call_args_list], [step['argv']] * 2)
            sleep.assert_called_once()
            execute.reset_mock()
            execute.side_effect = SetupError('conflict', 'port_conflict')
            with self.assertRaisesRegex(SetupError, 'conflict'):
                setup._step(step)
            self.assertEqual(execute.call_count, 1)
