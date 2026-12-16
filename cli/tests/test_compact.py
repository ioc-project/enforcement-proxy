# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""The compact contract stays offline until up, then binds one exact membership."""
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch

import yaml

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.management import resolve


class CompactTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.path = Path(temporary.name) / 'ioc.yaml'
        env = patch.dict(os.environ, clear=True, IOC_CF_ENFORCEMENT_ADDRESS='cfn:9003',
                         IOC_CFN_NAME='test', IOC_CF_MANAGEMENT_URL='https://cf.example',
                         OPENAI_BASE_URL='https://model.example/v1', IOC_PROXY_CLI_TOKEN='private')
        env.start()
        self.addCleanup(env.stop)
        self.source = dict(version=2, name='radar', runtime={'type': 'python'}, agents=['one', 'two'])
        self.row = dict(id='mas', name='radar', workspace_id='ws',
                        agents=[dict(name=name, agent_id=name + '-id') for name in ('two', 'model', 'one')])
        self.rows = [self.row]
        self.client = Mock()
        self.client.call.side_effect = self.read

    def read(self, path):
        return {'workspaces': {'workspaces': [dict(name='Default Workspace', cfn_id='cf', id='ws')]},
                'cognition-fabric-nodes': {'nodes': [dict(name='test', status='online', id='cf')]},
                'multi-agentic-systems': {'systems': self.rows}, 'mas': self.row}[path.split('/')[-1]]

    def setup(self, **kwargs):
        self.path.write_text(yaml.safe_dump(dict(self.source, **kwargs)))
        return Setup(self.path)

    def test_plan_only_and_explicit_registration(self):
        with patch('ioc_proxy_cli.management.Management.for_config', side_effect=AssertionError):
            app = self.setup()
            self.assertEqual(app.plan()['steps'], ['resolve', 'start-local-gateway'])
            self.assertNotIn('private', str(app.config.data))
            with self.assertRaises(SetupError):
                app.run('register')
            self.assertFalse(app.config.state.exists())
            self.assertEqual(self.setup(mas=dict(mode='register')).plan()['steps'][0], 'register')

    def test_failed_lookup_does_not_lock_the_installation_mode(self):
        self.rows = []
        app = self.setup()
        with patch('ioc_proxy_cli.management.Management.for_config', return_value=self.client):
            with self.assertRaisesRegex(SetupError, 'one matching MAS'):
                app.up()
        self.assertFalse((app.config.state / 'installation.json').exists())
        self.assertFalse(app.config.identity_path.exists())
        self.assertEqual(self.setup(mas=dict(mode='register')).plan()['steps'][0], 'register')

    def test_repeated_up_fails_closed_if_the_pin_is_lost(self):
        app = self.setup()
        with (patch('ioc_proxy_cli.management.Management.for_config', return_value=self.client),
              patch('ioc_proxy_cli.operations.docker_engine_id', side_effect=SetupError('offline'))):
            with self.assertRaisesRegex(SetupError, 'offline'):
                app.up()
            app.config.identity_path.unlink()
            with self.assertRaisesRegex(SetupError, 'missing pinned'):
                app.up()

    def test_read_only_and_pinned(self):
        app = self.setup()
        bound = resolve(app.config, self.client)
        self.assertEqual(bound['workloads'][0]['agent_ids'], {'one': 'one-id', 'two': 'two-id'})
        self.assertEqual(bound, resolve(app.config, self.client))
        self.row['agents'][0]['agent_id'] = 'changed'
        with self.assertRaisesRegex(SetupError, 'changed'):
            resolve(app.config, self.client)
        self.assertEqual(bound, app.identity())

    def test_absent_ambiguous_changed_and_extra(self):
        app = self.setup()
        for rows in ([], [self.row, self.row], [dict(self.row, name='radar-unknown')]):
            self.rows = rows
            with self.assertRaises(SetupError):
                resolve(app.config, self.client)
        original = self.row
        for changes in (dict(workspace_id='different'), dict(agents=original['agents'][:-1]),
                        dict(agents=original['agents'] + [dict(name='extra', agent_id='other')]),
                        dict(agents=[original['agents'][0]] * 3)):
            self.row = dict(original, **changes)
            self.rows = [self.row]
            with self.assertRaises(SetupError):
                resolve(app.config, self.client)
        self.assertFalse(app.config.identity_path.exists())

    def test_mcp_requires_matching_endpoint_and_operation(self):
        suffix = '-c006c980-ca56-4c21-934f-7cd23fc513fe'
        os.environ['MCP_SERVER_URL'] = 'https://tools.example/mcp'
        app = self.setup()
        self.row['name'] += suffix
        tool = dict(name='tools' + suffix, transport='streamable-http', id='tools-id',
                    config={'url': os.environ['MCP_SERVER_URL']})
        self.row['mcp_servers'] = [tool]
        self.assertEqual(resolve(app.config, self.client)['mas_id'], 'mas')
        for key in ('name', 'transport', 'config'):
            self.row['mcp_servers'] = [dict(tool, **{key: 'wrong'})]
            with self.assertRaises(SetupError):
                resolve(app.config, self.client)

    def test_no_guessing_or_implicit_destinations_for_long_form(self):
        for changes in (dict(agents=['one', 'ONE']), dict(agents=['one', {'key': 'two'}]),
                        dict(agents=['model']), dict(mas={'mode': 'existing', 'id': 'x'}),
                        dict(agents=[{'key': 'one'}], mas={'mode': 'register'}, fabric={'cfn_name': 'test'})):
            with self.assertRaises(SetupError):
                self.setup(**changes)
        os.environ['AI_GATEWAY_BASE_URL'] = 'https://second.example'
        with self.assertRaisesRegex(SetupError, 'multiple model'):
            self.setup()
        explicit = self.setup(providers=[dict(key='custom', setting='OPENAI_BASE_URL', url='https://a.example')])
        self.assertEqual(explicit.plan()['destinations'], ['OPENAI_BASE_URL'])
        del os.environ['OPENAI_BASE_URL']
        self.assertEqual(self.setup().plan()['destinations'], ['AI_GATEWAY_BASE_URL'])
        del os.environ['AI_GATEWAY_BASE_URL']
        with self.assertRaisesRegex(SetupError, 'OPENAI_BASE_URL'):
            self.setup()
