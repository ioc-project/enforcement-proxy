# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import contextlib
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from ioc_proxy_cli.cli import main
from ioc_proxy_cli.config import Config
from ioc_proxy_cli.management import registration_manifest
from ioc_proxy_cli.api import Setup


class DiscoveryTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(temp.name)
        self.base = Path('compose.yaml')
        self.base.write_text('services: {}')
        self.services = {
            'coordinator': {'environment': {'A2A_HTTP_URLS': '{"peer":"http://Worker:8000"}'}},
            'Worker': {'environment': {'MCP_SERVER_URL': 'http://tools:9000/mcp',
                                        'AI_GATEWAY_BASE_URL': 'https://secret.invalid/v1',
                                        'API_KEY': 'secret-token'}},
            'tools': {}, 'db': {},
        }
        self.model = {'name': 'native_project', 'services': self.services}
        renderer = patch('ioc_proxy_cli.operations.execute', side_effect=lambda *a, **kw: json.dumps(self.model))
        self.execute = renderer.start()
        self.addCleanup(renderer.stop)

    def run_init(self, *args, success=True):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            code = main(['init', '--json', '--discover', '--adapter', 'envoy', *args])
        result = json.loads(output.getvalue())
        self.assertNotIn('secret', output.getvalue())
        self.assertEqual(code, 0 if success else 2, result)
        if not success:
            self.assertFalse(Path('setup.yaml').exists())
            self.assertFalse(Path('setup.inputs').exists())
            return result['error']
        return result['data']

    def test_default_project_override_registration_and_private_outputs(self):
        override = Path('compose.override.yml')
        override.touch()
        result = self.run_init('--name', 'travel', '--cf-address', 'cfn:9003')
        self.execute.assert_called_once()
        argv = self.execute.call_args.args[0]
        self.assertEqual(argv[:2], ['docker', 'compose'])
        self.assertNotIn('--project-name', argv)
        self.assertEqual(argv[-8:], ['-f', str(self.base.resolve()), '-f', str(override.resolve()),
                                     'config', '--no-consistency', '--format', 'json'])
        config = Config.load('setup.yaml')
        self.assertEqual(config.data['proxy']['project'], 'native_project')
        self.assertEqual(config.data['platform']['cf_address'], 'cfn:9003')
        self.assertEqual(config.data['mas']['mode'], 'register')
        self.assertEqual(result['discovery']['excluded'], ['db'])
        self.assertEqual({link['protocol'] for link in result['discovery']['connections']}, {'a2a', 'mcp', 'llm'})
        registration = registration_manifest(config)
        self.assertEqual([m['workload_ref'] for m in registration['agents']],
                         ['compose:native_project/service:Worker', 'compose:native_project/service:coordinator'])
        self.assertEqual(registration['mcp_servers'][0]['config'], {'url': 'http://tools:9000/mcp'})
        self.assertEqual(registration['providers'][0]['setting'], 'AI_GATEWAY_BASE_URL')
        files = list(Path('setup.inputs').iterdir())
        self.assertEqual({p.name for p in files}, {'registration.yaml', 'runtime.env'})
        for path in files + [config.path]:
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertNotIn('secret', path.read_text())
        self.assertEqual(self.base.read_text(), 'services: {}')
        before = config.path.read_bytes()
        with contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(main(['init', '--json', '--discover', '--adapter', 'envoy']), 2)
        self.assertEqual(config.path.read_bytes(), before)
        self.execute.assert_called_once()

    def test_explicit_order_hints_provider_deduplication_and_no_credentials(self):
        self.services['ingress'] = {}
        self.services['db']['environment'] = {'OPENAI_BASE_URL': 'https://secret.invalid'}
        self.services['coordinator']['environment']['AI_GATEWAY_BASE_URL'] = 'https://secret.invalid/v1'
        self.model['x-ioc'] = {'roles': {'ingress': 'agent', 'db': 'ignore', 'tools': 'mcp_server'}}
        Path('docker-compose.yml').touch()
        Path('owner.env').write_text('API_KEY=secret-token\n')
        result = self.run_init('--project', 'native_project', '--env-file', 'owner.env',
                               '--compose-file', 'docker-compose.yml', '--compose-file', 'compose.yaml')
        self.assertEqual(result['missing_inputs'], ['platform.cf_address'])
        self.assertEqual(result['discovery']['agents'], ['Worker', 'coordinator', 'ingress'])
        self.assertEqual(result['discovery']['providers'], ['AI_GATEWAY_BASE_URL'])
        self.assertFalse(Path('setup.inputs/runtime.env').exists())
        argv = self.execute.call_args.args[0]
        self.assertEqual(argv[2:4], ['--project-name', 'native_project'])
        self.assertEqual(argv[-8:-4], ['-f', str(Path('docker-compose.yml').resolve()), '-f', str(self.base.resolve())])

    def test_directory_implies_discovery_and_pins_layers_in_merge_order(self):
        folder = Path('my app')
        folder.mkdir()
        names = ['docker-compose.yml', 'compose.envoy.yaml', 'compose.override.yml', 'compose.envoy.override.yaml']
        for name in names + ['compose.openshell.yaml', 'compose.init.yaml', 'compose.platform.yaml',
                             'compose.openshell.override.yaml', 'compose.ce.yaml']:
            (folder / name).touch()
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            code = main(['init', '--json', '--adapter', 'envoy', '--compose-dir', str(folder),
                         '--config', 'other/setup.yaml'])
        self.assertEqual(code, 0, output.getvalue())
        expected = [str((folder / name).resolve()) for name in names]
        self.assertEqual(json.loads(output.getvalue())['data']['discovery']['compose_files'], expected)
        self.assertEqual(Config.load('other/setup.yaml').data['proxy']['compose_files'], expected)
        argv = self.execute.call_args.args[0]
        self.assertEqual([argv[i+1] for i, arg in enumerate(argv) if arg == '-f'], expected)
        self.assertEqual(argv[argv.index('--project-directory') + 1], str(folder.resolve()))

    def test_directory_errors_never_fall_back_to_current_directory(self):
        folder = Path('app')
        folder.mkdir()
        for path in ['', 'not-found', 'compose.yaml', 'app']:
            with self.subTest(path=path):
                self.run_init('--compose-dir', path, success=False)
        for name in ['compose.openshell.yaml', 'compose.override.yaml']:
            (folder / name).touch()
        self.run_init('--compose-dir', 'app', success=False)
        for name in ['compose.envoy.yml', 'compose.envoy.yaml']:
            (folder / name).touch()
        self.run_init('--compose-dir', 'app', success=False)
        self.run_init('--compose-dir', 'app', '--compose-file', 'compose.yaml', success=False)
        self.execute.assert_not_called()

    def test_wizard_can_replace_an_automatic_selection_in_order(self):
        Path('compose.openshell.yaml').touch()
        Path('custom.yml').touch()
        output = io.StringIO()
        with patch('sys.stdin.isatty', return_value=True), contextlib.redirect_stdout(output), \
                patch.object(output, 'isatty', return_value=True), \
                patch('ioc_proxy_cli.interactive.choose', side_effect=['edit', 'custom.yml', 'compose.yaml', 'done', 'save']):
            code = main(['init', '--name', 'demo', '--adapter', 'openshell', '--compose-dir', '.',
                         '--platform', 'external', '--cf-address', 'cf:9003', '--ce', 'none'])
        self.assertEqual(code, 0, output.getvalue())
        self.assertIn('compose.yaml → compose.openshell.yaml', output.getvalue())
        self.assertEqual(Config.load('setup.yaml').data['proxy']['compose_files'],
                         [str(Path('custom.yml').resolve()), str(self.base.resolve())])
        self.execute.assert_called_once()

    def test_wizard_handles_ambiguous_files_before_render(self):
        Path('docker-compose.yaml').touch()
        output = io.StringIO()
        with patch('sys.stdin.isatty', return_value=True), contextlib.redirect_stdout(output), \
                patch.object(output, 'isatty', return_value=True), contextlib.redirect_stderr(io.StringIO()), \
                patch('ioc_proxy_cli.interactive.choose', return_value='cancel'):
            code = main(['init', '--name', 'demo', '--adapter', 'envoy', '--compose-dir', '.',
                         '--platform', 'external', '--cf-address', 'cf:9003', '--ce', 'none'])
        self.assertEqual(code, 2)
        self.assertIn('Multiple Compose files', output.getvalue())
        self.execute.assert_not_called()
        self.assertFalse(Path('setup.inputs').exists())

    def test_refuses_ambiguous_files_and_incompatible_modes_before_render(self):
        for args in [('--infra', 'kubernetes', '--compose-file', 'compose.yaml'), ('--mas', 'existing'), ('--profile', 'app.yaml'),
                     ('--identity-file', 'ids'), ('--registration-file', 'reg'), ('--cf-address', 'secret@host:80')]:
            with self.subTest(args=args):
                self.assertEqual(self.run_init(*args, success=False)['code'], 'arguments')
        Path('docker-compose.yml').touch()
        self.run_init(success=False)
        self.base.unlink()
        Path('docker-compose.yml').unlink()
        self.run_init(success=False)
        self.execute.assert_not_called()

    def test_rejects_ambiguous_or_unsafe_connections_without_writes(self):
        for env in [
            {'MCP_SERVER_URL': 'http://unknown:8080'},
            {'MCP_SERVER_URL': 'http://tools:8000/other'},
            {'A2A_HTTP_URLS': '{"a":"http://tools"}'},
            {'A2A_HTTP_URLS': '{"a":"http://Worker","a":"http://Worker"}'},
            {'A2A_HTTP_URLS': '[]'}, {'OPENAI_BASE_URL': None},
            {'AI_GATEWAY_BASE_URL': 'http://other.invalid'},
            {'MCP_SERVER_URL': 'http://user:secret@tools/mcp'},
            {'OPENAI_BASE_URL': 'https://model.invalid?key=secret'},
            {'MCP_SERVER_URL': 'http://${UNRESOLVED}/mcp'},
        ]:
            with self.subTest(setting=list(env)):
                self.services['another'] = {'environment': env}
                self.assertEqual(self.run_init(success=False)['code'], 'compose_discovery')

    def test_rejects_conflicting_and_stale_hints_and_unknown_topologies(self):
        for roles in [{'stale': 'agent'}, {'tools': 'agent'}, {'tools': 'ignore'}, {'db': 'mcp_server'},
                      {'db': 'invalid'}, None]:
            self.model['x-ioc'] = {'roles': roles}
            self.run_init(success=False)
        self.model = {'name': 'test', 'services': {'planner': {'depends_on': ['db']}, 'db': {}}}
        self.run_init(success=False)

    def test_wizard_previews_and_cancels_before_writing(self):
        output = io.StringIO()
        with patch('sys.stdin.isatty', return_value=True), contextlib.redirect_stdout(output), \
                patch.object(output, 'isatty', return_value=True), contextlib.redirect_stderr(io.StringIO()), \
                patch('ioc_proxy_cli.interactive.choose', side_effect=['discover', 'use', 'cancel']):
            code = main(['init', '--name', 'demo', '--infra', 'docker-compose', '--adapter', 'openshell',
                         '--platform', 'external', '--cf-address', 'cf:9003', '--ce', 'none'])
        self.assertEqual(code, 2)
        self.assertIn('coordinator → Worker (A2A)', output.getvalue())
        self.assertIn('Worker → tools (MCP)', output.getvalue())
        self.assertNotIn('secret', output.getvalue())
        self.assertEqual(list(Path.cwd().iterdir()), [self.base.resolve()])


@unittest.skipUnless(shutil.which('docker'), 'Docker CLI is not installed')
class ComposeDiscoveryTest(unittest.TestCase):
    def test_native_example_and_noa_adapters_without_a_daemon(self):
        if subprocess.run(['docker', 'compose', 'version'], capture_output=True).returncode:
            self.skipTest('Docker Compose is not installed')
        demos = Path(__file__).resolve().parents[2] / 'qualification/docker-compose'
        for demo in ('example-mas', 'noa'):
            for adapter in ('envoy', 'openshell'):
                with self.subTest(demo=demo, adapter=adapter), tempfile.TemporaryDirectory() as tmp:
                    root = demos / demo
                    target = Path(tmp) / 'setup.yaml'
                    env = dict(PATH=os.environ['PATH'], HOME=str(Path.home()), DOCKER_HOST='unix://' + tmp + '/absent.sock',
                               DEMO_ROOT=str(root), DEMO_PLATFORM='linux/amd64', DEMO_MAS_IMAGE='example:test',
                               DEMO_IDENTITY_DIRECTORY=tmp,
                               NOA_RUNTIME_UID='1000', NOA_RUNTIME_GID='1000',
                               EXAMPLE_RUNTIME_UID='1000', EXAMPLE_RUNTIME_GID='1000',
                               OTLP_HTTP_ENDPOINT='http://collector:4318',
                               EXAMPLE_OPENSHELL_OTLP_HTTP_ENDPOINT='http://host.openshell.internal:4318',
                               AI_GATEWAY_BASE_URL='https://model.invalid/v1', AI_GATEWAY_API_KEY='fake-api-key')
                    if 'DOCKER_CONFIG' in os.environ:
                        env['DOCKER_CONFIG'] = os.environ['DOCKER_CONFIG']
                    output = io.StringIO()
                    with patch.dict(os.environ, env, clear=True), contextlib.redirect_stdout(output):
                        code = main(['init', '--discover', '--json', '--adapter', adapter, '--name', demo,
                                     '--config', str(target), '--cf-address', 'cfn:9003', '--project', demo,
                                     '--compose-dir', str(root / 'compose')])
                        self.assertEqual(code, 0, output.getvalue())
                        setup = Setup(Config.load(target))
                        report = setup.run('compatibility')
                        self.assertEqual(report['status'], 'needs-verification', report['checks'])
                        self.assertEqual(setup.plan()['action'], 'up')
                    preview = json.loads(output.getvalue())['data']['discovery']
                    expected = (['compose.yaml'] if demo == 'noa' else []) + [f'compose.{adapter}.yaml']
                    self.assertEqual([Path(p).name for p in preview['compose_files']], expected)
                    if demo == 'noa':
                        moderator = 'noa-moderator' if adapter == 'envoy' else 'noa'
                        self.assertEqual(set(preview['agents']), {moderator, 'noa-schedule-agent',
                                         'noa-itinerary-agent', 'noa-concierge-agent'})
                        self.assertEqual(preview['mcp_servers'], ['noa-mcp'])
                        self.assertEqual(preview['providers'], ['AI_GATEWAY_BASE_URL'])
                    else:
                        self.assertEqual(preview['agents'], ['coordinator', 'worker'])
                        self.assertEqual(preview['mcp_servers'], ['mcp'])
                    for text in [output.getvalue(), target.read_text(), (Path(tmp) / 'setup.inputs/registration.yaml').read_text()]:
                        self.assertNotIn('fake-api-key', text)
                        self.assertNotIn('model.invalid', text)
