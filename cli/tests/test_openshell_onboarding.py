# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""The v2 native adapter must keep the v1 trust and ownership boundaries."""
from copy import deepcopy
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config, document
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.management import registration_manifest
from ioc_proxy_cli.operations import literal_env, proxy_steps, proxy_values, wait_bindings


class OpenShellOnboardingTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.path = self.root / 'ioc.yaml'
        examples = Path(__file__).parents[1] / 'examples'
        self.compose = document(examples / 'openshell-compose.yaml')
        self.kube = document(examples / 'openshell-kubernetes.yaml')
        self.flags = self.kube['proxy']['openshell']
        self.flags.update(cni_qualified=True, agent_sandbox_installed=True)
        self.env = dict(IOC_CF_ENFORCEMENT_ADDRESS='cfn:9003', IOC_CF_MANAGEMENT_URL='https://management',
                        OPENSHELL_GATEWAY='travel', OPENSHELL_GATEWAY_ENDPOINT='https://gateway:18820',
                        OPENSHELL_GATEWAY_ID='physical-owner', OPENSHELL_CLI_CONFIG_DIRECTORY='/trust/cli',
                        OPENSHELL_GATEWAY_PUBLIC_KEY_FILE='/trust/jwt/public.pem',
                        OPENSHELL_MIDDLEWARE_TLS_DIRECTORY='/trust/tls',
                        OPENSHELL_CLIENT_IMAGE='cli@sha256:' + 'a' * 64,
                        OPENSHELL_MIDDLEWARE_IMAGE='middleware@sha256:' + 'b' * 64)
        for key in ('OPENSHELL_CLI_CONFIG_DIRECTORY', 'OPENSHELL_GATEWAY_PUBLIC_KEY_FILE',
                    'OPENSHELL_MIDDLEWARE_TLS_DIRECTORY'):
            target = self.root / Path(self.env[key]).name
            if key.endswith('_FILE'):
                target.touch()
            else:
                target.mkdir()
            self.env[key] = str(target)
        env = patch.dict(os.environ, self.env)
        env.start()
        self.addCleanup(env.stop)
        self.model = {'name': 'travel', 'services': {
            'planner': {'image': 'agent:dev', 'environment': {'MCP_SERVER_URL': 'http://tools:8000/mcp'}},
            'tools': {'image': 'tools:dev'}}}
        (self.root / 'compose.yaml').write_text(yaml.safe_dump(self.model))

    def setup(self, source):
        self.path.write_text(yaml.safe_dump(source))
        return Setup(Config.load(self.path))

    def test_compose_lifecycle_and_adapter_ownership(self):
        self.compose['proxy']['environment']['CF_ENFORCEMENT_TIMEOUT'] = '1500ms'
        setup = self.setup(self.compose)
        self.assertEqual(setup.plan()['adapter'], 'openshell')
        self.assertFalse(setup.config.state.exists())

        def execute(argv, **kwargs):
            if 'config' in argv:
                return json.dumps(self.model)
            return 'engine' if 'info' in argv else '{}'

        with patch('ioc_proxy_cli.operations.execute', side_effect=execute):
            setup.up()
            setup.up()
            setup.status()
            env = literal_env(setup.config.state / 'runtime.env')
            self.assertEqual(env['RUNTIME_ADAPTER'], 'openshell')
            self.assertEqual(env['OPENSHELL_GATEWAY_ID'], 'physical-owner')
            self.assertEqual(env['CF_ENFORCEMENT_TIMEOUT'], '1500ms')
            self.assertEqual(env['CF_ENFORCEMENT_ALLOW_PLAINTEXT'], 'false')
            self.assertTrue(json.loads(env['AUDIT_REDACT_PATTERNS']))
            self.assertEqual(document(env['RUNTIME_IDENTITY_FILE']), setup.identity())
            for proxy in ({'adapter': 'envoy'}, {'adapter': 'openshell', 'environment': {
                    **self.compose['proxy']['environment'], 'OPENSHELL_GATEWAY_ID': 'other'}}):
                with self.assertRaisesRegex(SetupError, 'scope differs'):
                    self.setup({**self.compose, 'proxy': proxy}).down()
            setup.down()
        self.assertFalse((self.root / 'setup.yaml').exists())

    def test_missing_trust_blocks_activation_before_cf_registration(self):
        self.compose.update(mas={'mode': 'register'}, fabric={'cfn_name': 'demo'},
                            agents=[{'service': 'planner', 'name': 'planner'}], mcp_servers=[])
        Path(self.env['OPENSHELL_GATEWAY_PUBLIC_KEY_FILE']).unlink()
        setup = self.setup(self.compose)
        self.assertFalse(setup.doctor()['ready'])
        with patch('ioc_proxy_cli.operations.execute', side_effect=AssertionError), self.assertRaisesRegex(
                SetupError, 'OPENSHELL_GATEWAY_PUBLIC_KEY_FILE'):
            setup.up()
        self.assertFalse(setup.config.state.exists())

    def test_qualification_tracks_resolved_images(self):
        from ioc_proxy_cli.qualification import _binding
        self.kube['runtime']['manifests'] = ['deployment.yaml']
        (self.root / 'deployment.yaml').write_text('kind: Deployment\nmetadata: {name: planner}\n')
        scope = self.root / 'scope.json'
        scope.write_text('{}')
        with patch('ioc_proxy_cli.qualification._scope', return_value={'inputs': []}):
            before, _ = _binding(self.setup(self.kube).config, scope)
            with patch.dict(os.environ, OPENSHELL_CLIENT_IMAGE='client@sha256:' + 'c' * 64):
                after, _ = _binding(self.setup(self.kube).config, scope)
        self.assertNotEqual(before['config_sha256'], after['config_sha256'])
        self.assertEqual(before['files'], after['files'])

    def test_kubernetes_timeout_covers_slow_sandbox_activation_and_retirement(self):
        config = self.setup(self.kube).config
        self.assertEqual(config.proxy_timeout, 600)
        upgrade = next(step['argv'] for step in proxy_steps(config) if 'argv' in step)
        self.assertEqual(upgrade[upgrade.index('--timeout') + 1], '600s')
        for retire in (False, True):
            with self.subTest(retire=retire), \
                    patch('ioc_proxy_cli.operations.document', return_value={}), \
                    patch('ioc_proxy_cli.operations.binding_snapshot', return_value=({}, [{}])), \
                    patch('ioc_proxy_cli.operations.readiness', side_effect=[False, True]), \
                    patch('ioc_proxy_cli.operations.time.monotonic', side_effect=[0, 181]), \
                    patch('ioc_proxy_cli.operations.time.sleep') as sleep:
                result = wait_bindings(config, retire=retire)
                self.assertEqual(result['phase'], 'Retired' if retire else 'Active')
                sleep.assert_called_once_with(1)

    def test_native_kubernetes_timeout_is_bounded_and_configurable(self):
        self.kube['proxy']['timeout'] = 12
        config = self.setup(self.kube).config
        with patch('ioc_proxy_cli.operations.document', return_value={}), \
                patch('ioc_proxy_cli.operations.binding_snapshot', return_value=({}, [])), \
                patch('ioc_proxy_cli.operations.readiness', return_value=False), \
                patch('ioc_proxy_cli.operations.time.monotonic', side_effect=[0, 12]), \
                self.assertRaisesRegex(SetupError, 'timed out'):
            wait_bindings(config)
        for invalid in (0, -1, True, '600', None):
            self.kube['proxy']['timeout'] = invalid
            with self.subTest(invalid=invalid), self.assertRaisesRegex(SetupError, 'positive integer'):
                self.setup(self.kube)
        self.compose['proxy']['timeout'] = 42
        with self.assertRaisesRegex(SetupError, 'native Kubernetes'):
            self.setup(self.compose)

    def test_kubernetes_inline_values_and_scope(self):
        self.kube['proxy']['environment']['OPENSHELL_CF_TLS_SECRET'] = 'trusted-cfn'
        deadlines = {'CF_ENFORCEMENT_TIMEOUT': '5s', 'OPENSHELL_MIDDLEWARE_TIMEOUT': '6500ms',
                     'OPENSHELL_GATEWAY_TIMEOUT': '8s'}
        self.kube['proxy']['environment'].update(deadlines)
        self.kube['runtime'].update(operator_namespace='system', release='proxy')
        setup = self.setup(self.kube)
        self.assertEqual(setup.plan(), setup.up(dry_run=True))
        self.assertEqual(setup.images()['images']['OPENSHELL_CLIENT_IMAGE'], self.env['OPENSHELL_CLIENT_IMAGE'])
        self.assertFalse(setup.config.state.exists())
        self.assertEqual(setup.identity()['workloads'][0]['workload_ref'], 'kubernetes:agents/Deployment:planner')
        with patch('ioc_proxy_cli.operations.execute', return_value='v4.2.3'):
            setup.run('enroll')
            setup.run('enroll')
        values = document(setup.config.state / 'proxy-values.yaml')
        self.assertEqual(values['openshell'], dict(enabled=True, cniQualified=True, agentSandboxInstalled=True))
        operator = values['operator']
        entry = operator['identities']['travel-identities']
        self.assertEqual(entry['adapter'], 'openshell')
        self.assertEqual(json.loads(entry['identity']), setup.identity())
        self.assertEqual(operator['runtime']['CF_ENFORCEMENT_ADDRESS'], 'cfn:9003')
        for key, value in deadlines.items():
            self.assertEqual(operator['runtime'][key], value)
        self.assertEqual(operator['runtime']['CF_ENFORCEMENT_TLS_KEY_FILE'], '/run/cfn-tls/tls.key')
        self.assertFalse(operator['development']['allowInsecure'])
        self.assertEqual(document(self.path), self.kube)
        self.assertEqual(proxy_values(setup.config, setup.identity()), values)

    def test_registration_projects_native_workload_and_provider(self):
        for source, key, expected in ((self.compose, 'service', 'compose:travel/service:planner'),
                                      (self.kube, 'deployment', 'kubernetes:agents/Deployment:planner')):
            source.update(mas={'mode': 'register'}, fabric={'cfn_name': 'test-node'},
                          agents=[{key: 'planner', 'name': 'planner'}],
                          providers=[{'setting': 'OPENAI_BASE_URL', 'name': 'model'}],
                          mcp_servers=[{key: 'tools', 'name': 'tools', 'transport': 'streamable-http',
                                        'config': {'url': 'http://tools:8000/mcp'}}])
            setup = self.setup(source)
            members = registration_manifest(setup.config)
            self.assertEqual(members['agents'][0]['workload_ref'], expected)
            self.assertEqual(members['providers'][0]['key'], 'model')
            self.assertEqual(setup.plan('register')['adapter'], 'openshell')
            source['agents'].append({key: 'planner', 'name': 'another'})
            with self.assertRaisesRegex(SetupError, 'distinct owner'):
                self.setup(source)
            self.assertFalse(setup.config.state.exists())

    def test_fail_before_registration_or_native_commands(self):
        bad = []
        for source, overrides in (
                (self.compose, {'OPENSHELL_GATEWAY_ENDPOINT': 'http://gateway:8080',
                                'OPENSHELL_CLI_CONFIG_DIRECTORY': '/', 'OPENSHELL_GATEWAY_PUBLIC_KEY_FILE': '/key',
                                'OPENSHELL_MIDDLEWARE_PORT': '70000', 'OPENSHELL_GATEWAY_ID': 'bad\ninput',
                                'OPENSHELL_MIDDLEWARE_TLS_DIRECTORY': '/trust/../tls',
                                'OPENSHELL_MIDDLEWARE_TIMEOUT': '2s', 'CF_ENFORCEMENT_TIMEOUT': '4s',
                                'OPENSHELL_GATEWAY_TIMEOUT': '5s',
                                'OPERATOR_DOCKER_IMAGE': '${IOC_PROXY_CLI_TOKEN}',
                                'RUNTIME_IDENTITY_FILE': 'unsafe', 'OPENSHELL_CLIENT_IMAGE': 'inapplicable'}),
                (self.kube, {'OPENSHELL_CLIENT_IMAGE': 'client:latest', 'OPENSHELL_MIDDLEWARE_IMAGE': 'short@sha256:abc',
                             'OPENSHELL_CNI_QUALIFIED': 'true', 'OPENSHELL_GATEWAY': 'external',
                             'OPENSHELL_MIDDLEWARE_TIMEOUT': '4s', 'OPENSHELL_GATEWAY_TIMEOUT': '3000ms',
                             'CF_ENFORCEMENT_TIMEOUT': '3000ms', 'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'yes'})):
            for key, value in overrides.items():
                item = deepcopy(source)
                item['proxy']['environment'][key] = value
                bad.append(item)
            bad.extend([{**source, 'workloads': []}, {**source, 'runtime': {'type': 'python'}},
                        {**source, 'agents': [*source['agents'], {**source['agents'][0], 'id': 'another'}]}])
        for timeout in ('4.5s', '30001ms', 'bad'):
            item = deepcopy(self.kube)
            item['proxy']['environment']['OPENSHELL_GATEWAY_TIMEOUT'] = timeout
            bad.append(item)
        for key in self.flags:
            for value in ('true', False, 1):
                item = deepcopy(self.kube)
                item['proxy']['openshell'][key] = value
                bad.append(item)
        for key in self.compose['proxy']['environment']:
            item = deepcopy(self.compose)
            del item['proxy']['environment'][key]
            bad.append(item)
        with patch('ioc_proxy_cli.operations.execute', side_effect=AssertionError):
            for index, item in enumerate(bad):
                with self.subTest(case=index), self.assertRaises(SetupError):
                    self.setup(item)
        self.assertFalse((self.root / '.ioc-proxy-cli').exists())
