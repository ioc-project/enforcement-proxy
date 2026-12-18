# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import contextlib
import io
import json
import os
import runpy
import shutil
import subprocess
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.cli import main
from ioc_proxy_cli.config import Config
from ioc_proxy_cli.management import registration_manifest
from ioc_proxy_cli.api import Setup


def deployment(name, **env):
    return {'apiVersion': 'apps/v1', 'kind': 'Deployment',
            'metadata': {'name': name, 'namespace': 'travel'},
            'spec': {'template': {'metadata': {'labels': {'app': name}},
                                  'spec': {'containers': [{'name': name, 'env': [
                                      {'name': k, 'value': v} for k, v in env.items()]}]}}}}


def service(name, app):
    return {'apiVersion': 'v1', 'kind': 'Service', 'metadata': {'name': name, 'namespace': 'travel'},
            'spec': {'selector': {'app': app}}}


class ManifestDiscoveryTest(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(root.name)
        self.folder = Path('my app')
        self.folder.mkdir()
        self.web = deployment('gateway', A2A_HTTP_URLS='{"a":"http://peer.travel.svc.cluster.local:80"}')
        self.agent = deployment('worker', MCP_SERVER_URL='http://tools:9000/mcp',
                                AI_GATEWAY_BASE_URL='http://sensitive-marker.invalid/v1')
        self.tools = deployment('tool-backend')
        self.peer = service('peer', 'worker')
        self.docs = [self.web, self.peer, self.agent, service('tools', 'tool-backend'), self.tools,
                     deployment('database'), {'kind': 'Secret', 'stringData': {'key': 'sensitive-marker'}}]
        self.path = self.folder / 'app.yaml'
        self.setup = Path('out/setup.yaml')

    def invoke(self, *args, ok=True):
        self.path.write_text('---\n' + '\n---\n'.join(map(json.dumps, self.docs)))
        out = io.StringIO()
        with patch('subprocess.run', side_effect=AssertionError('unexpected command')), contextlib.redirect_stdout(out):
            code = main(['init', '--json', '--adapter', 'envoy', '--config', str(self.setup), *args])
        self.assertNotIn('sensitive-marker', out.getvalue())
        self.assertEqual(code, 0 if ok else 2, out.getvalue())
        if not ok:
            self.assertFalse(self.setup.parent.exists())
            return json.loads(out.getvalue())['error']
        return json.loads(out.getvalue())['data']

    def test_directory_native_list_and_saved_compatibility_inputs(self):
        more = self.folder / 'b.json'
        more.write_text(json.dumps({'kind': 'List', 'items': self.docs[3:]}))
        self.docs = self.docs[:3]
        (self.folder / 'nested').mkdir()
        (self.folder / 'nested/extra.yaml').write_text('bad: [')
        result = self.invoke('--manifest-dir', str(self.folder), '--context', 'offline', '--name', 'example')
        preview = result['discovery']
        self.assertEqual(preview['namespace'], 'travel')
        self.assertEqual(preview['agents'], ['gateway', 'worker'])
        self.assertEqual(preview['mcp_servers'], ['tool-backend'])
        self.assertEqual(preview['providers'], ['AI_GATEWAY_BASE_URL'])
        self.assertEqual(preview['excluded'], ['database'])
        self.assertEqual(preview['services'], {'peer': 'worker', 'tools': 'tool-backend'})
        cfg = Config.load(self.setup)
        self.assertEqual(cfg.data['proxy']['application_files'], [str(self.path.resolve()), str(more.resolve())])
        self.assertNotIn('compose_files', cfg.data['proxy'])
        self.assertEqual(cfg.data['kubernetes']['context'], 'offline')
        reg = registration_manifest(cfg)
        self.assertEqual(reg['agents'][0]['workload_ref'], 'kubernetes:travel/Deployment:gateway')
        self.assertEqual(reg['mcp_servers'][0]['config']['url'], 'http://tools:9000/mcp')
        self.assertNotIn('sensitive-marker', json.dumps(reg))
        self.assertEqual(Setup(cfg).compatibility()['status'], 'needs-verification')
        self.assertEqual({p.name for p in Path('out/setup.inputs').iterdir()}, {'registration.yaml', 'proxy-values.yaml'})

    def test_explicit_files_namespace_selection_and_unresolved_provider(self):
        extra = Path('more.yml')
        extra.write_text(json.dumps(deployment('entry')))
        self.docs.append(deployment('other') | {'metadata': {'namespace': 'other', 'name': 'other'}})
        env = self.agent['spec']['template']['spec']['containers'][0]['env']
        env[-1] = {'name': 'AI_GATEWAY_BASE_URL', 'valueFrom': {'secretKeyRef': {'name': 'sensitive-marker', 'key': 'url'}}}
        Path('values.yaml').write_text('{}')
        result = self.invoke('--infra', 'kubernetes', '--manifest-file', str(extra), '--manifest-file', str(self.path),
                             '--namespace', 'travel', '--agent-deployment', 'entry', '--values-file', 'values.yaml')
        self.assertEqual(result['discovery']['agents'], ['entry', 'gateway', 'worker'])
        self.assertEqual(result['discovery']['unresolved_providers'], ['AI_GATEWAY_BASE_URL'])
        self.assertIn('kubernetes.context', result['missing_inputs'])
        self.assertEqual(Config.load(self.setup).data['proxy']['values_file'], str(Path('values.yaml').resolve()))

    def test_current_directory(self):
        os.chdir(self.folder)
        self.path = Path('app.yml')
        result = self.invoke('--infra', 'kubernetes', '--discover')
        self.assertEqual(result['discovery']['manifest_files'], [str(self.path.resolve())])

    def test_reject_conflicts_without_writing(self):
        for args in [('--infra', 'docker-compose'), ('--mas', 'existing'), ('--profile', 'x'),
                     ('--identity-file', 'x'), ('--registration-file', 'x'), ('--project', 'x'),
                     ('--compose-file', 'x'), ('--manifest-file', 'x'), ('--agent-deployment', 'absent'),
                     ('--agent-deployment', 'tool-backend'), ('--namespace', 'missing')]:
            with self.subTest(args=args):
                self.invoke('--manifest-dir', str(self.folder), *args, ok=False)

    def test_ambiguous_or_unresolved_inputs(self):
        for extra in [self.peer, self.agent, deployment('extra', MCP_SERVER_URL='http://other.external'),
                      deployment('extra', MCP_SERVER_URL='http://sensitive-marker:password@tools'),
                      deployment('extra', MCP_SERVER_URL='http://tools.other.svc'),
                      deployment('extra', MCP_SERVER_URL='http://peer'),
                      deployment('extra', OPENAI_BASE_URL='${UNRESOLVED}'),
                      deployment('extra') | {'metadata': {'name': 'extra', 'namespace': 'other'}}]:
            with self.subTest(extra=extra['kind']):
                self.docs.append(extra)
                self.invoke('--manifest-dir', str(self.folder), ok=False)
                self.docs.pop()
        self.peer['spec']['selector'] = {}
        self.invoke('--manifest-dir', str(self.folder), ok=False)
        self.peer['spec']['selector'] = {'app': 'worker'}
        self.tools['spec']['template']['metadata']['labels'] = {'app': 'worker'}
        self.invoke('--manifest-dir', str(self.folder), ok=False)

    def test_envoy_discovers_entry_from_local_moderator_only(self):
        self.docs.extend([deployment('entry', APP_MODERATOR_URL='http://peer.travel:80'),
                          deployment('portal', DASHBOARD_URL='http://peer')])
        preview = self.invoke('--manifest-dir', str(self.folder))['discovery']
        self.assertEqual(preview['agents'], ['entry', 'gateway', 'worker'])
        self.assertEqual(preview['ingress_agents'], {'entry': 'worker'})
        self.assertIn('portal', preview['excluded'])
        self.assertFalse(any(c['source'] == 'entry' for c in preview['connections']))

    def test_untrusted_or_unrelated_moderator_cannot_add_an_agent(self):
        self.docs.append(service('db', 'database'))
        for target in ('http://peer.foreign', 'http://tools', 'http://db', 'http://sensitive-marker@peer'):
            with self.subTest(target=target):
                self.docs.append(deployment('entry', APP_MODERATOR_URL=target))
                self.invoke('--manifest-dir', str(self.folder), ok=False)
                self.docs.pop()

    def test_openshell_keeps_entry_outside_the_agent_set(self):
        self.docs.append(deployment('entry', APP_MODERATOR_URL='http://peer'))
        preview = self.invoke('--manifest-dir', str(self.folder), '--adapter', 'openshell')['discovery']
        self.assertEqual(preview['agents'], ['gateway', 'worker'])
        self.assertIn('entry', preview['excluded'])

    def test_interactive_namespace_choice_and_cancellation(self):
        other = deployment('gateway')
        other['metadata']['namespace'] = 'control'
        self.path.write_text(json.dumps({'kind': 'List', 'items': [other, *self.docs]}))
        args = ['init', '--adapter', 'envoy', '--name', 'demo', '--manifest-file', str(self.path),
                '--context', 'offline', '--cluster-provider', 'existing', '--platform', 'external', '--cf-address', 'cfn:9003', '--ce', 'none']
        for answers in ([':cancel'], ['travel', 'save']):
            out = io.StringIO()
            with patch('sys.stdin.isatty', return_value=True), patch.object(out, 'isatty', return_value=True), \
                    contextlib.redirect_stdout(out), contextlib.redirect_stderr(io.StringIO()), \
                    patch('ioc_proxy_cli.interactive.choose', side_effect=answers) as choose:
                code = main(args)
            self.assertEqual(list(dict(choose.call_args_list[0].args[1])), ['control', 'travel', ':cancel'])
            if len(answers) == 1:
                self.assertEqual(code, 2)
                self.assertFalse(Path('setup.yaml').exists())
                self.assertFalse(Path('setup.inputs').exists())
            else:
                self.assertEqual(code, 0)
                cfg = Config.load('setup.yaml')
                self.assertEqual(cfg.data['kubernetes']['namespace'], 'travel')
                self.assertEqual(len(registration_manifest(cfg)['agents']), 2)

    def test_preview_and_cancel(self):
        self.path.write_text(json.dumps({'kind': 'List', 'items': self.docs}))
        out = io.StringIO()
        with patch('sys.stdin.isatty', return_value=True), patch.object(out, 'isatty', return_value=True), \
                contextlib.redirect_stdout(out), contextlib.redirect_stderr(io.StringIO()), \
                patch('ioc_proxy_cli.interactive.choose', return_value='cancel'):
            code = main(['init', '--adapter', 'envoy', '--name', 'demo', '--manifest-file', str(self.path),
                         '--context', 'offline', '--cluster-provider', 'existing', '--platform', 'external', '--cf-address', 'cfn:9003', '--ce', 'none'])
        self.assertEqual(code, 2)
        self.assertIn('Kubernetes namespace travel', out.getvalue())
        self.assertNotIn('sensitive-marker', out.getvalue())
        self.assertFalse(Path('setup.inputs').exists())


    def test_unqualified_namespace_and_service_port(self):
        for doc in self.docs[:-1]:
            doc['metadata'].pop('namespace')
        self.invoke('--manifest-dir', str(self.folder), ok=False)
        self.peer['spec']['ports'] = [{'port': 80, 'protocol': 'UDP'}]
        self.invoke('--manifest-dir', str(self.folder), '--namespace', 'travel', ok=False)
        self.peer['spec']['ports'] = [{'port': 80}]
        result = self.invoke('--manifest-dir', str(self.folder), '--namespace', 'travel')
        self.assertEqual(result['discovery']['namespace'], 'travel')

    def test_provider_conflicts_and_indirect_local_urls(self):
        env = self.web['spec']['template']['spec']['containers'][0]['env']
        for setting in ['AI_GATEWAY_BASE_URL', 'MCP_SERVER_URL', 'A2A_HTTP_URLS']:
            env.append({'name': setting, 'valueFrom': {'configMapKeyRef': {'name': 'sensitive-marker', 'key': 'k'}}})
            self.invoke('--manifest-dir', str(self.folder), ok=False)
            env.pop()

    def test_bad_directory_and_missing_files(self):
        for directory in ['', 'missing', str(self.path)]:
            self.invoke('--manifest-dir', directory, ok=False)
        self.invoke('--manifest-file', str(self.path), '--manifest-file', str(self.path), ok=False)
        self.invoke('--manifest-file', 'missing.yml', ok=False)
        (self.folder / 'extra.yaml').write_text('invalid: [sensitive-marker')
        self.invoke('--manifest-dir', str(self.folder), ok=False)

    def test_wizard_discovers_from_current_directory_and_saves(self):
        os.chdir(self.folder)
        Path('resources.yml').write_text(json.dumps({'kind': 'List', 'items': self.docs}))
        out = io.StringIO()
        with patch('sys.stdin.isatty', return_value=True), patch.object(out, 'isatty', return_value=True), \
                contextlib.redirect_stdout(out), patch('ioc_proxy_cli.interactive.choose',
                                                       side_effect=['discover', 'save']) as choose:
            code = main(['init', '--adapter', 'envoy', '--name', 'demo', '--infra', 'kubernetes',
                         '--context', 'offline', '--cluster-provider', 'existing', '--platform', 'external', '--cf-address', 'cfn:9003', '--ce', 'none'])
        self.assertEqual(code, 0)
        self.assertIn('discover', dict(choose.call_args_list[0].args[1]))
        self.assertIn('Service peer → Deployment worker', out.getvalue())
        self.assertEqual(Config.load('setup.yaml').data['mas']['mode'], 'register')


@unittest.skipUnless(shutil.which('helm'), 'Helm is not installed')
class RenderedManifestTest(unittest.TestCase):
    def test_demo_registrations_match_native_workloads_without_cluster(self):
        demos = Path(__file__).resolve().parents[2] / 'qualification/mini-kube'
        for demo in ('example-mas', 'noa'):
            with self.subTest(demo=demo), tempfile.TemporaryDirectory() as tmp:
                root = demos / demo
                namespace = 'ioc-' + demo + '-demo'
                helm = ['helm', 'template', demo, str(root / 'helm'), '-n', namespace]
                if demo == 'example-mas':
                    configure = runpy.run_path(str(root / 'scripts/workloads.py'))['configure']
                    values = Path(tmp) / 'values.json'
                    values.write_text(json.dumps(configure({}, {})))
                    helm.extend(['-f', str(values), '--show-only', 'templates/application.yaml'])
                else:
                    helm.extend(['--show-only', 'templates/stack.yaml'])
                manifest = Path(tmp) / 'rendered.yaml'
                manifest.write_bytes(subprocess.check_output(helm, env=dict(os.environ, KUBECONFIG=tmp + '/absent')))
                setup = Path(tmp) / 'setup.yaml'
                output = io.StringIO()
                with patch('subprocess.run', side_effect=AssertionError('unexpected command')), \
                        contextlib.redirect_stdout(output):
                    code = main(['init', '--json', '--adapter', 'envoy', '--manifest-file', str(manifest),
                                 '--config', str(setup), '--context', 'offline', '--cf-address', 'cfn:9003'])
                    self.assertEqual(code, 0, output.getvalue())
                    cfg = Config.load(setup)
                    reg = registration_manifest(cfg)
                    self.assertEqual(Setup(cfg).compatibility()['status'], 'needs-verification')
                    self.assertEqual(Setup(cfg).plan()['action'], 'up')
                expected = yaml.safe_load((root / 'config/identities.yaml').read_text())
                self.assertEqual({(kind, m['workload_ref']) for group, kind in
                                  [('agents', 'agent'), ('mcp_servers', 'mcp_server')] for m in reg[group]},
                                 {(m['kind'], m['workload_ref']) for m in expected['workloads']})
                self.assertEqual({m['setting'] for m in reg['providers']},
                                 {m['setting'] for m in expected.get('external_destinations', [])})
