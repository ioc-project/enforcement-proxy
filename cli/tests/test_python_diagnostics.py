# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from contextlib import redirect_stdout
from io import StringIO
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli import cli, local, operations, workloads
from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.errors import SetupError


class Diagnostics(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        env = patch.dict(os.environ, MODEL_URL='https://model.test/v1', TOOLS_URL='https://ToolS.Test/mcp',
                         IOC_CF_ENFORCEMENT_ADDRESS='cfn:9003', IOC_PROXY_CLI_TOKEN='private-token')
        env.start()
        self.addCleanup(env.stop)
        self.examples = Path(__file__).parents[1] / 'examples'

    def load(self, example='python', register=False):
        data = yaml.safe_load((self.examples / (example + '.yaml')).read_text())
        if register:
            data.update(mas={'mode': 'register'}, fabric={'cfn_name': 'test', 'management_url': 'https://cf.test'})
            for field in ('agents', 'mcp_servers', 'providers'):
                for item in data.get(field, []):
                    item.pop('id')
        path = self.root / 'ioc.yaml'
        path.write_text(yaml.safe_dump(data))
        return Setup(path)

    def test_inventory_and_live_failure(self):
        setup = self.load('radar-python')
        report = setup.doctor()
        self.assertEqual(report['identities']['process']['analyst'], 'id-3')
        self.assertEqual(report['internal_calls'], 'off')
        self.assertFalse(report['enforcement_verified'])
        self.assertNotIn('private-token', json.dumps(report))
        self.assertEqual(setup.config.data['proxy']['settings']['MCP_SERVER_URL'], 'https://tools.test/mcp')
        with redirect_stdout(StringIO()) as stream:
            self.assertEqual(cli.main(['doctor', '--live', '--json', '-f', str(setup.config.path)]), 2)
        self.assertFalse(json.loads(stream.getvalue())['data']['ready'])
        self.assertFalse(setup.config.state.exists())
        self.assertIsNone(self.load(register=True).doctor()['identities']['process']['supervisor'])

    def test_live_does_not_mistake_connectivity_for_enforcement(self):
        setup = self.load()
        probe = dict(agents=setup.doctor()['identities']['process'], mas='REPLACE_MAS_ID',
                     listeners=True, tcp={'cf': True, 'OPENAI_BASE_URL': True})
        with patch.object(setup, 'status', return_value={'phase': 'Listening'}), \
                patch('ioc_proxy_cli.diagnostics.document', return_value={}), \
                patch('ioc_proxy_cli.diagnostics.owned', return_value='a' * 64), \
                patch.object(operations, 'execute', side_effect=lambda *a, **k: json.dumps(probe)):
            report = setup.doctor(live=True)
            self.assertTrue(report['ready'])
            self.assertFalse(report['enforcement_verified'])
            for change in ({'mas': 'wrong'}, {'agents': {}}, {'listeners': False}, {'tcp': {'cf': True}}):
                with patch.dict(probe, change):
                    self.assertFalse(setup.doctor(live=True)['ready'])

    def test_missing_application_and_bind_overlap(self):
        setup = self.load('radar-compose')
        self.assertFalse(setup.doctor()['ready'])
        with self.assertRaisesRegex(SetupError, 'runtime.file'):
            setup.plan()
        alias = self.root / 'alias'
        alias.symlink_to(self.root)
        for path in (self.root, self.root.parent, alias, setup.config.state / 'child'):
            services = {'app': {'volumes': [{'source': str(path), 'type': 'bind', 'target': '/app'}]}}
            with self.assertRaisesRegex(SetupError, 'exposes'):
                workloads.compose_override(setup.config, setup.identity(), 'a' * 32, self.root, services)

    def test_preflight_before_registration_and_recovery(self):
        setup = self.load('radar-compose', register=True)
        (self.root / 'compose.yaml').write_text('services: {}')
        services = {}
        def inspect(config, *args):
            return json.dumps({'services': services}) if args[0] == 'compose' else ''
        with patch.object(workloads, 'docker', side_effect=inspect), \
                patch.object(workloads, 'register', side_effect=SetupError('recover')) as register:
            with self.assertRaisesRegex(SetupError, 'enabled Compose service'):
                setup.up()
            register.assert_not_called()
            self.assertFalse((setup.config.state / 'installation.json').exists())
            services['app'] = {'image': 'test'}
            with self.assertRaisesRegex(SetupError, 'recover'):
                setup.up(recover_mas_id='known-mas')
            register.assert_called_once_with(setup.config, recover_id='known-mas')

    def test_unhealthy_or_missing_is_not_adopted(self):
        setup = self.load('radar-compose')
        config = setup.config
        target = config.data['proxy']['target']
        owner, cid = 'b' * 32, 'c' * 64
        receipt = {'owner': owner, 'ids': {'app': cid}, 'services': ['app']}
        info = {'Config': {'Labels': {workloads.LABEL: owner, 'com.docker.compose.service': 'app',
                                      'com.docker.compose.project': target['project']}},
                'State': {'Running': True, 'Health': {'Status': 'unhealthy'}}}
        with patch.object(workloads, 'docker', side_effect=[cid, json.dumps(info)]):
            self.assertEqual(workloads.containers(config, target, receipt)['app'], (cid, False))
        with patch.object(workloads, 'docker', return_value='') as docker, \
                patch.object(operations, 'docker_engine_id', return_value='engine'):
            with self.assertRaisesRegex(SetupError, 'container missing'):
                workloads.compose(config, 'up', receipt, self.root / 'receipt', setup.identity(), {})
            self.assertEqual(docker.call_count, 1)

    def test_all_leaves_and_gateway_logs(self):
        manifest = {'agents': {'a': '1', 'b': '2'}, 'routes': {'a': {'model': ''}, 'b': {'model': ''}}, 'port': 8080}
        with patch.object(local, 'document', return_value=manifest), patch.object(local, 'connection') as connect:
            from unittest.mock import Mock
            connect.side_effect = [(Mock(), '/first'), OSError('missing second certificate')]
            self.assertFalse(local.ready('manifest', 8080))
        with patch.object(operations.subprocess, 'run') as native:
            native.return_value.returncode = 0
            native.return_value.stdout = ''
            native.return_value.stderr = 'gateway unavailable'
            self.assertEqual(local.docker(self.load().config, 'logs'), 'gateway unavailable')
            self.assertEqual(operations.execute(['docker', 'ps']), '')
