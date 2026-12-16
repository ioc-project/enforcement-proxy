# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from copy import deepcopy
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli import local, runtime
from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import document
from ioc_proxy_cli.errors import SetupError

PARENT = '00-' + 'a' * 32 + '-' + 'b' * 16 + '-01'


class PythonGatewayTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.path = Path(temp.name) / 'ioc.yaml'
        env = patch.dict(os.environ, IOC_CF_ENFORCEMENT_ADDRESS='cfn:9003',
                         IOC_PROXY_CLI_TOKEN='secret', MODEL_URL='https://example.org/v1',
                         TOOLS_URL='http://host.docker.internal:9000/mcp')
        env.start()
        self.addCleanup(env.stop)
        self.source = document(Path(__file__).parents[1] / 'examples/radar-python.yaml')

    def load(self, source):
        self.path.write_text(yaml.safe_dump(source))
        return Setup(self.path)

    def test_offline_preview_and_membership(self):
        setup = self.load(self.source)
        self.assertEqual(setup.plan(), setup.up(dry_run=True))
        self.assertEqual(setup.plan()['agents'], ['analyst', 'researcher', 'supervisor'])
        self.assertFalse(setup.compatibility()['runtime_checked'])
        self.assertEqual(setup.status()['phase'], 'Stopped')
        self.assertEqual(setup.doctor()['checks'][1]['name'], 'docker')
        self.assertFalse(setup.config.state.exists())
        inputs = local.gateway_input(setup.config, setup.identity())
        self.assertEqual(inputs['Agents']['researcher'], 'id-2')
        self.assertEqual(inputs['MCPID'], 'tools-id')
        self.assertNotIn('secret', json.dumps(inputs))

    def test_invalid_runtime(self):
        for runtime_patch in ({'command': 'python app.py'}, {'command': []}, {'port': 0},
                              {'port': True}, {'image': '--privileged'}, {'file': 'compose.yaml'}):
            bad = deepcopy(self.source)
            bad['runtime'].update(runtime_patch)
            with self.subTest(runtime_patch), self.assertRaises(SetupError):
                self.load(bad)
        for url in ('https://user:password@host/v1', 'http://127.0.0.1:123', 'http://model/?key=secret'):
            bad = deepcopy(self.source)
            bad['providers'][0]['url'] = url
            with self.assertRaises(SetupError):
                self.load(bad)
        self.source['agents'][1]['key'] = 'supervisor'
        with self.assertRaises(SetupError):
            self.load(self.source)

    def test_gateway_ownership_reuse_and_launch(self):
        setup = self.load(self.source)
        commands = []

        def fake(config, *args):
            commands.append(args)
            return 'a' * 64 if args[0] in ('create', 'ps') else ''

        with patch.object(local, 'docker', side_effect=fake), patch.object(local, 'ready', return_value=True), \
                patch.object(local.operations, 'docker_engine_id', return_value='engine') as engine, \
                patch.object(local.subprocess, 'run') as run:
            result = setup.up()
            self.assertEqual(setup.up(), result)
            run.assert_not_called()
            self.assertEqual(sum(cmd[0] == 'create' for cmd in commands), 1)
            self.assertIn('127.0.0.1:18444:18444', next(cmd for cmd in commands if cmd[0] == 'create'))
            self.assertNotIn('secret', repr(commands))
            run.return_value.returncode = 7
            self.assertEqual(setup.run('run'), 7)
            self.assertEqual(run.call_args.args[0], ['python3', 'app.py'])
            env = run.call_args.kwargs['env']
            self.assertNotIn('IOC_PROXY_CLI_TOKEN', env)
            self.assertEqual(env['IOC_PYTHON_CLIENTS'], result['IOC_PYTHON_CLIENTS'])
            engine.return_value = 'other'
            with self.assertRaises(SetupError):
                setup.down()
            self.assertFalse(any(cmd[0] == 'rm' for cmd in commands))
            engine.return_value = 'engine'
            self.source['agents'][0]['id'] = 'changed'
            with self.assertRaisesRegex(SetupError, 'inputs changed'):
                self.load(self.source).up()
            setup.down()
            self.assertEqual(commands[-1], ('rm', '-f', 'a' * 64))
            self.assertFalse(Path(result['IOC_PYTHON_CLIENTS']).parent.exists())

    def test_nested_context_and_mcp_activity(self):
        payload = {'method': 'tools/call', 'params': {'_meta': {'traceparent': PARENT}}}
        with patch.dict(os.environ, IOC_PYTHON_CLIENTS='fixture'), patch.object(runtime, 'connection') as resolve:
            from unittest.mock import Mock
            client = Mock()
            resolve.return_value = client, '/ioc/test'
            with runtime.agent('outer'):
                with self.assertRaises(RuntimeError), runtime.agent('inner'):
                    runtime.post_json('MCP_SERVER_URL', payload)
                    self.assertEqual(resolve.call_args.args[1], 'inner')
                    self.assertEqual(client.request.call_args.args[3]['traceparent'], PARENT)
                    raise RuntimeError()
                runtime.post_json('OPENAI_BASE_URL', {}, traceparent=PARENT)
                self.assertEqual(resolve.call_args.args[1], 'outer')
                with self.assertRaises(SetupError):
                    runtime.post_json('MCP_SERVER_URL', payload, traceparent=PARENT.replace('a', 'c'))
                with self.assertRaises(SetupError):
                    runtime.post_json('OPENAI_BASE_URL', {}, traceparent=PARENT.replace('a', '0'))
                with self.assertRaises(SetupError):
                    runtime.post_json('OPENAI_BASE_URL', {}, traceparent=PARENT, headers={'Host': 'other'})
            with self.assertRaises(SetupError):
                runtime.post_json('OPENAI_BASE_URL', {}, traceparent=PARENT)
            self.assertEqual(resolve.call_count, 2)
