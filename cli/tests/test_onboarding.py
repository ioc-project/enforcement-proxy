# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from contextlib import redirect_stdout
from copy import deepcopy
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.cli import main
from ioc_proxy_cli.config import Config, document
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.operations import literal_env


class OnboardingTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.path = self.root / 'ioc.yaml'
        self.source = document(Path(__file__).parents[1] / 'examples/ioc.yaml')
        self.model = {'name': 'travel', 'services': {
            'planner': {'image': 'planner:qualified', 'healthcheck': {'test': ['CMD', '/ready']},
                        'environment': {'MCP_SERVER_URL': 'http://tools:8000/mcp'}},
            'tools': {'image': 'tools:qualified', 'healthcheck': {'test': ['CMD', '/ready']}}}}
        (self.root / 'compose.yaml').write_text(yaml.safe_dump(self.model))
        env = patch.dict(os.environ, IOC_CF_ENFORCEMENT_ADDRESS='cfn:9003', IOC_PROXY_CLI_TOKEN='hidden-token')
        env.start()
        self.addCleanup(env.stop)

    def load(self, source):
        self.path.write_text(yaml.safe_dump(source))
        return Config.load(self.path)

    def test_read_only_commands_and_alias(self):
        config = self.load(self.source)
        for command in ('config', 'doctor', 'plan', 'images'):
            out = io.StringIO()
            with redirect_stdout(out):
                self.assertEqual(main([command, '-f', str(self.path), '--json']), 0)
            self.assertTrue(json.loads(out.getvalue())['ok'])
            self.assertNotIn('hidden-token', out.getvalue())
        self.assertFalse(config.state.exists())
        self.assertEqual(Setup(config).plan(), Setup(config).up(dry_run=True))

    def test_lifecycle_with_fake_docker(self):
        self.source['proxy'] = {'environment': {'CF_ENFORCEMENT_TIMEOUT': '5s'}}
        config = self.load(self.source)
        setup = Setup(config)
        def execute(argv, **kwargs):
            if 'config' in argv:
                return json.dumps(self.model)
            if 'info' in argv:
                return 'engine'
            return '{}'
        with patch('ioc_proxy_cli.operations.execute', side_effect=execute):
            for _ in range(2):
                setup.up()
            setup.status()
            setup.down()
        self.assertEqual(document(config.identity_path), setup.identity())
        self.assertEqual(config.identity_path.stat().st_mode & 0o777, 0o600)
        runtime = config.state / 'runtime.env'
        self.assertNotIn('hidden-token', runtime.read_text())
        values = literal_env(runtime)
        self.assertEqual(values['CF_ENFORCEMENT_ADDRESS'], 'cfn:9003')
        self.assertEqual(values['CF_ENFORCEMENT_TIMEOUT'], '5s')
        self.assertEqual(values['COMPOSE_FILE'], str((self.root / 'compose.yaml').resolve()))
        self.assertEqual(document(self.path), self.source)

    def test_explicit_reference_and_provider(self):
        self.source['fabric'] = {'enforcement_address': '${TEST_ENDPOINT}'}
        self.source['providers'] = [{'setting': 'OPENAI_BASE_URL', 'id': 'provider-1'}]
        with patch.dict(os.environ, TEST_ENDPOINT='node:9090'):
            config = self.load(self.source)
        self.assertEqual(config.data['platform']['cf_address'], 'node:9090')
        self.assertEqual(Setup(config).identity()['external_destinations'][0]['agent_id'], 'provider-1')

    def test_shared_agents_preview_and_activation_guard(self):
        source = document(Path(__file__).parents[1] / 'examples/radar.yaml')
        config = self.load(source)
        setup = Setup(config)
        preview = setup.plan()
        self.assertEqual(preview['steps'], [])
        self.assertIn('blocked', preview)
        self.assertEqual(preview['shared_agents'], {'compose:radar/service:app': ['analyst', 'researcher', 'supervisor']})
        identity = preview['identity']
        self.assertEqual(len(identity['workloads']), 1)
        self.assertNotIn('agent_id', identity['workloads'][0])
        from ioc_proxy_cli.identity import revision
        self.assertEqual(revision(identity), '85cf63f1ad13dabad463735cdcb70235dfd77d4af7893ca39a33ac52b7a0100b')
        source['agents'].reverse()
        self.assertEqual(Setup(self.load(source)).identity(), identity)
        self.assertFalse(setup.doctor()['ready'])
        report = setup.compatibility(input_files=['compose.yaml'])
        self.assertTrue(any(item['code'] == 'shared_agent_identity' and item['status'] == 'blocked'
                            for item in report['checks']))
        with patch('ioc_proxy_cli.operations.execute', side_effect=AssertionError):
            for action in ('up', 'proxy-up'):
                with self.assertRaises(SetupError) as error:
                    setup.run(action)
                self.assertEqual(error.exception.code, 'shared_agent_identity')
        self.assertFalse(config.state.exists())

    def test_hybrid_and_conflicts(self):
        source = document(Path(__file__).parents[1] / 'examples/radar.yaml')
        source['agents'].append({'service': 'worker', 'id': 'worker-id'})
        source['mcp_servers'] = [{'service': 'tools', 'id': 'tools-id'}]
        workloads = Setup(self.load(source)).identity()['workloads']
        self.assertEqual(len(workloads), 3)
        self.assertEqual(next(w['agent_id'] for w in workloads if 'agent_id' in w), 'worker-id')
        for group, item in (
            ('agents', {'key': 'analyst', 'service': 'app', 'id': 'id-4'}),
            ('agents', {'key': 'bad/key', 'service': 'app', 'id': 'id-4'}),
            ('agents', {'key': 'extra', 'service': 'app', 'id': 'worker-id'}),
            ('agents', {'service': 'other', 'id': 'id-1'}),
            ('providers', {'setting': 'OPENAI_BASE_URL', 'id': 'id-3'}),
            ('mcp_servers', {'service': 'app', 'id': 'mcp'}),
        ):
            bad = deepcopy(source)
            bad.setdefault(group, []).append(item)
            with self.subTest(item=item), self.assertRaises(SetupError):
                self.load(bad)

    def test_invalid_inputs_fail_without_state(self):
        for patch_data in [
            {'runtime': {'type': 'python'}}, {'version': 2.0}, {'unexpected': True},
            {'agents': [{'service': 'tools', 'id': 'other'}]},
            {'agents': [{'service': 'planner', 'id': 'x'}, {'service': 'planner', 'id': 'y'}]},
            {'proxy': {'environment': {'RUNTIME_IDENTITY_FILE': 'bad'}}},
            {'proxy': {'environment': {'LOG_LEVEL': 'info\nX=bad'}}},
            {'fabric': {'enforcement_address': 'prefix-${TEST_ENDPOINT}'}},
            {'fabric': {'enforcement_address': '${UNDEFINED_TEST_ADDRESS}'}},
            {'fabric': {'management_url': 'https://user:pass@example.org'}},
            {'mas': {'mode': 'register', 'id': 'bad'}},
        ]:
            with self.subTest(patch_data=patch_data), self.assertRaises(SetupError):
                self.load({**deepcopy(self.source), **patch_data})
        self.assertFalse((self.root / '.ioc-proxy-cli').exists())
