# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Public examples must work when copied out of the checkout."""
from contextlib import redirect_stdout
import io
import json
import os
from pathlib import Path
import shutil
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.cli import main
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli import operations

ROOT = Path(__file__).resolve().parents[2]


class StandaloneExamples(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(self.root)
        image = 'example.org/client@sha256:' + 'a' * 64
        env = patch.dict(os.environ, IOC_CF_ENFORCEMENT_ADDRESS='cf:9003',
                         IOC_CF_MANAGEMENT_URL='http://management:9000',
                         OPENSHELL_GATEWAY='gateway', OPENSHELL_GATEWAY_ID='physical-owner',
                         OPENSHELL_GATEWAY_ENDPOINT='https://gateway:18820',
                         OPENSHELL_CLI_CONFIG_DIRECTORY='/trust/cli',
                         OPENSHELL_GATEWAY_PUBLIC_KEY_FILE='/trust/key.pem',
                         OPENSHELL_MIDDLEWARE_TLS_DIRECTORY='/trust/tls',
                         OPENSHELL_CLIENT_IMAGE=image, OPENSHELL_MIDDLEWARE_IMAGE=image,
                         IOC_KUBE_CONTEXT='test-context', IOC_PROXY_VALUES_FILE='values.yaml')
        env.start()
        self.addCleanup(env.stop)
        Path('values.yaml').write_text('operator: {runtime: {LOG_LEVEL: warn}}')
        self.path = self.root / 'ioc.yaml'

    def copy(self, name, filename='ioc.yaml'):
        app = ROOT / 'demos' / name
        for path in app.glob('compose*.yaml'):
            shutil.copy(path, self.root)
        shutil.copy(app / filename, self.path)
        return yaml.safe_load(self.path.read_text())

    def test_portable_plans_use_native_runtime_without_plugins(self):
        for name in ('example-mas', 'noa'):
            for filename in ('ioc.yaml', 'ioc.openshell.yaml', 'ioc.kubernetes.yaml', 'ioc.kubernetes.openshell.yaml'):
                with self.subTest(name=name, filename=filename):
                    source = self.copy(name, filename)
                    kube = 'kubernetes' in filename
                    if kube and 'openshell' in filename:
                        with self.assertRaisesRegex(SetupError, 'qualification'):
                            Setup(self.path)
                        source['proxy']['openshell'].update(cni_qualified=True, agent_sandbox_installed=True)
                        self.path.write_text(yaml.safe_dump(source))
                    setup = Setup(self.path)
                    self.assertIsNone(setup.config.launcher)
                    self.assertEqual(setup.config.data['platform']['mode'], 'external')
                    self.assertEqual(setup.config.data['ce']['mode'], 'existing')
                    for action in ('up', 'down'):
                        self.assertTrue(all(s['component'] not in ('platform', 'ce') for s in setup.plan(action)['steps']))
                    with patch('subprocess.run', side_effect=AssertionError('offline preview')):
                        steps = setup.plan()['steps']
                    self.assertFalse(setup.config.state.exists())
                    operations_in_order = [s['operation'] for s in steps if 'operation' in s]
                    self.assertEqual([op for op in operations_in_order if 'ingress' not in op][:2], ['register', 'associate-ce'])
                    if kube:
                        self.assertIn('wait-active', operations_in_order)
                        self.assertEqual(setup.config.data['infra'], 'kubernetes')
                        self.assertEqual(setup.config.data['kubernetes']['context'], 'test-context')
                        self.assertNotIn('apply', [v for step in steps for v in step.get('argv', [])])
                    else:
                        self.assertEqual([s['argv'][-1] for s in steps if 'argv' in s], ['build', 'up'])
                        build = next(step['argv'] for step in steps if step.get('component') == 'application' and 'argv' in step)
                        project = build[build.index('--project-name') + 1]
                        self.assertEqual(project, name + ('-build' if 'openshell' in filename else ''))
                        self.assertEqual(setup.config.data['proxy']['project'], name)
                        services = yaml.safe_load(Path(source['runtime']['file']).read_text())['services']
                        for member in source['agents'] + source['mcp_servers']:
                            self.assertIn(member['service'], services)
                        self.assertTrue(any('build' in spec for spec in services.values()))
                        self.assertTrue(setup.config.inline_environment['AUDIT_REDACT_PATTERNS'])
                        self.assertEqual(setup.config.inline_environment['ENFORCEMENT_FAILURE_POSTURE'], 'fail_closed')

    def test_example_mcp_endpoint_matches_each_runtime(self):
        # The protected Kubernetes Service forwards 8001 to the guard on 8002.
        for filename in ('ioc.yaml', 'ioc.openshell.yaml', 'ioc.kubernetes.yaml', 'ioc.kubernetes.openshell.yaml'):
            with self.subTest(filename=filename):
                profile = self.copy('example-mas', filename)
                port = 8001 if filename == 'ioc.kubernetes.yaml' else 8000
                self.assertEqual(profile['mcp_servers'][0]['config']['url'], f'http://mcp:{port}/mcp')

    def test_config_precedence(self):
        self.copy('example-mas')
        def plan(*args):
            out = io.StringIO()
            with redirect_stdout(out):
                main(['--json', 'plan', *args])
            return json.loads(out.getvalue())['data']['name']
        self.assertEqual(plan(), 'example-mas')
        shutil.copy(ROOT / 'demos/noa/ioc.yaml', 'setup.yaml')
        self.assertEqual(plan(), 'noa')
        self.assertEqual(plan('-f', 'ioc.yaml'), 'example-mas')

    def test_native_envoy_preserves_admin_values(self):
        self.copy('example-mas', 'ioc.kubernetes.yaml')
        setup = Setup(self.path)
        with patch.object(operations, 'write_private'):
            values = operations.proxy_values(setup.config, {'workloads': []})
        self.assertEqual(values['operator']['runtime']['LOG_LEVEL'], 'warn')
        self.assertEqual(values['operator']['runtime']['CF_ENFORCEMENT_ADDRESS'], 'cf:9003')
        self.assertNotIn('openshell', values)
        Path('values.yaml').unlink()
        with self.assertRaisesRegex(SetupError, 'missing'):
            setup.plan()

    def test_reject_invalid_inputs_before_management(self):
        for key, value in [('runtime', {'build': 'true'}), ('ce', {'readiness_url': 'http://secret@ce'}),
                           ('ce', {'mode': 'managed'}), ('proxy', {'values_file': 'values.yaml'})]:
            with self.subTest(key=key, value=value):
                source = self.copy('example-mas')
                source[key].update(value)
                self.path.write_text(yaml.safe_dump(source))
                with self.assertRaises(SetupError):
                    Setup(self.path)

    def test_ingress_rejects_foreign_and_replaced_containers(self):
        self.copy('example-mas')
        config = Setup(self.path).config
        owned, other = 'a' * 64, 'b' * 64
        def run(operation, results):
            with patch.object(operations, 'execute', side_effect=results) as execute:
                operations.compose_ingress(config, operation)
            return [call.args[0] for call in execute.call_args_list]

        with self.assertRaisesRegex(SetupError, 'another installation'):
            run('check-ingress', [other, str(self.root)])
        self.assertEqual(len(run('check-ingress', [''])), 1)
        run('record-ingress', [owned, str(self.root)])
        run('check-ingress', [owned, str(self.root)])
        with self.assertRaisesRegex(SetupError, 'another installation'):
            run('stop-ingress', [owned, '/other'])
        with self.assertRaisesRegex(SetupError, 'another installation'):
            run('stop-ingress', [other, str(self.root)])
        cmd = run('stop-ingress', [owned, str(self.root), ''])[-1]
        self.assertEqual(cmd, ['docker', 'container', 'stop', owned])
        self.assertEqual(len(run('stop-ingress', [''])), 1)
