# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Native application inputs qualify the existing public operator contracts."""
import importlib.util
import json
import os
import runpy
import shutil
import subprocess
import sys
import tempfile
import types
from unittest import mock
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'demos/mini-kube/example-mas'
SPEC = importlib.util.spec_from_file_location('native_example_workloads', DEMO / 'scripts/workloads.py')
workloads = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(workloads)
GUARD = 'guard@sha256:' + 'a' * 64


def configure(adapter='envoy', active=True):
    return workloads.configure({'adapter': adapter, 'mas': {'id': 'canonical-mas'}, 'images': {}},
                               {'DEMO_ADAPTER': adapter}, {'mcp-guard': GUARD}, activate=active)


def environment(workload):
    return {item['name']: item.get('value') for item in workload['podSpec']['containers'][0]['env']}


class NativeWorkloads(unittest.TestCase):
    def test_envoy_uses_public_loopback_guard_and_injected_mesh(self):
        actual = configure()
        self.assertEqual(set(actual['application']), {'coordinator', 'worker', 'mcp'})
        for role, workload in actual['application'].items():
            pod = workload['podSpec']
            self.assertEqual(pod['serviceAccountName'], role)
            self.assertFalse(pod['automountServiceAccountToken'])
            self.assertEqual(pod['containers'][0]['securityContext']['runAsUser'], 10001)
            self.assertEqual(pod['securityContext']['fsGroup'], 10001)
            self.assertEqual([c['name'] for c in pod['containers']], ['app'])
            self.assertNotIn('istio-proxy', str(pod))
            self.assertNotIn('AGENT_ID', environment(workload))
            self.assertNotIn('MAS_ID', environment(workload))
        mcp = actual['application']['mcp']
        self.assertEqual(environment(mcp)['MCP_SERVER_HOST'], '127.0.0.1')
        self.assertEqual(environment(mcp)['MCP_SERVER_PORT'], '8001')
        self.assertEqual(environment(mcp)['MCP_INGRESS_PORT'], '8002')
        self.assertEqual(mcp['servicePorts'][0]['targetPort'], 8002)
        guard = mcp['podSpec']['initContainers'][0]
        self.assertEqual(guard['image'], GUARD)
        self.assertEqual(guard['securityContext']['capabilities']['add'], ['NET_ADMIN', 'BPF'])
        self.assertNotIn('command', guard)
        self.assertNotIn('env', guard)
        self.assertEqual(environment(actual['application']['coordinator'])['A2A_HTTP_URLS'], '{"worker":"http://worker:8000"}')

    def test_active_guard_requires_immutable_release_image(self):
        with self.assertRaisesRegex(ValueError, 'immutable'):
            workloads.configure({'images': {}}, {}, activate=True)

    def test_shadi_declares_only_operator_host_integration_facts(self):
        actual = configure('shadi')
        coordinator, worker, mcp = (actual['application'][r] for r in ('coordinator', 'worker', 'mcp'))
        self.assertEqual(environment(coordinator)['SHADI_HOST_SERVICE'], 'coordinator-host')
        self.assertEqual(environment(coordinator)['A2A_HTTP_URLS'], '{"worker":"http://worker:8000/message:send"}')
        self.assertEqual(environment(worker)['SHADI_MCP_HOST_SERVICE'], 'worker-mcp')
        self.assertEqual(environment(worker)['SHADI_MCP_TOOLS'], '["normalize_text"]')
        self.assertEqual(environment(mcp)['SHADI_MCP_HOST_SERVICE'], 'mcp-host')
        self.assertEqual(coordinator['servicePorts'][0]['targetPort'], 18080)
        self.assertEqual(mcp['servicePorts'][0]['targetPort'], 8001)
        for workload in actual['application'].values():
            pod = workload['podSpec']
            self.assertEqual(pod['securityContext']['fsGroup'], 65532)
            self.assertEqual(pod['securityContext']['runAsUser'], 10001)
            app = pod['containers'][0]
            self.assertEqual(app['securityContext']['runAsUser'], 10001)
            for probe in ('startupProbe', 'readinessProbe', 'livenessProbe'):
                check = app[probe]['exec']['command'][-1]
                self.assertIn("proc / 'net/tcp'", check)
                self.assertNotIn('urlopen', check)
            self.assertEqual(pod['volumes'], [{'name': 'tmp', 'emptyDir': {}}])
            self.assertNotIn('initContainers', pod)
            self.assertNotIn('SHADI_PEERS', environment(workload))
            self.assertEqual(workload['podAnnotations'], {'sidecar.istio.io/inject': 'false'})

    def test_staging_is_inert_and_configuration_does_not_mutate_input(self):
        source = {'images': {'example-mas': 'local:dev'}, 'workloads': {'platform': {'replicas': 1}}}
        actual = workloads.configure(source, {})
        self.assertNotIn('application', source)
        self.assertEqual(actual['workloads'], source['workloads'])
        self.assertTrue(all(w['replicas'] == 0 for w in actual['application'].values()))
        self.assertEqual(actual['images']['example-mas'], 'local:dev')

    def test_native_entrypoint_binds_mcp_only_on_loopback(self):
        uvicorn = types.ModuleType('uvicorn')
        uvicorn.run = mock.Mock()
        app = types.ModuleType('example_mas.app')
        app.create_app = mock.Mock(return_value='real-app-factory')
        modules = {'uvicorn': uvicorn, 'example_mas': types.ModuleType('example_mas'), 'example_mas.app': app}
        source = DEMO / 'application/example_mas/__main__.py'
        for role, host, port in (('mcp', '127.0.0.1', 8001), ('worker', '0.0.0.0', 8000)):
            with mock.patch.dict(sys.modules, modules), mock.patch.dict(os.environ, {'EXAMPLE_ROLE': role}, clear=True):
                runpy.run_path(str(source), run_name='example_mas.__main__')
            uvicorn.run.assert_called_with('real-app-factory', host=host, port=port)

    def test_minikube_application_has_own_sources_and_real_pinned_sdk(self):
        app = DEMO / 'application'
        self.assertIn('ioa-observe-sdk==1.1.1', (app / 'requirements.txt').read_text())
        self.assertFalse(any(p.is_symlink() for p in app.rglob('*')))
        self.assertNotIn('docker-compose', (app / 'Dockerfile').read_text())
        self.assertIn('MCP_SERVER_HOST', (app / 'example_mas/__main__.py').read_text())
        for name in ('app.py', 'observation.py', 'transport.py', 'config.py', 'mcp_stdio.py'):
            self.assertEqual((app / 'example_mas' / name).read_bytes(),
                             (ROOT / 'demos/docker-compose/example-mas/application/example_mas' / name).read_bytes())


@unittest.skipUnless(shutil.which('helm'), 'Helm is required for native admission contract checks')
class NativeRender(unittest.TestCase):
    def render(self, adapter):
        import yaml
        base = yaml.safe_load((DEMO / 'helm/values.yaml').read_text())
        values = workloads.configure(base, {'DEMO_ADAPTER': adapter}, {'mcp-guard': GUARD}, activate=True)
        with tempfile.NamedTemporaryFile(mode='w', suffix='.yaml') as file:
            yaml.safe_dump(values, file)
            file.flush()
            output = subprocess.check_output(['helm', 'template', 'example', str(DEMO / 'helm'),
                                               '-n', 'ioc-example-mas-demo', '-f', file.name], text=True)
        return [item for item in yaml.safe_load_all(output) if item]

    def test_envoy_render_admission_roles_and_loopback_policy(self):
        objects = self.render('envoy')
        deployments = {o['metadata']['name']: o for o in objects if o['kind'] == 'Deployment'}
        for role in workloads.ROLES:
            pod = deployments['ioc-scale-demo-example-mas-' + role]['spec']['template']
            self.assertEqual(pod['metadata']['labels']['istio.io/rev'], 'example')
            self.assertNotIn('sidecar.istio.io/inject', pod['metadata']['annotations'])
            self.assertEqual([c['name'] for c in pod['spec']['containers']], ['app'])
        by_kind_name = {(o['kind'], o['metadata']['name']): o for o in objects}
        mcp = by_kind_name[('Service', 'mcp')]
        self.assertEqual(mcp['spec']['ports'][0]['port'], 8001)
        self.assertEqual(mcp['spec']['ports'][0]['targetPort'], 8002)
        ingress = by_kind_name[('NetworkPolicy', 'mcp-ingress')]['spec']['ingress']
        self.assertEqual(ingress, [{'from': [{'podSelector': {'matchLabels': {'app': 'worker'}}}],
                                    'ports': [{'protocol': 'TCP', 'port': 8002}]}])
        for role, caller in (('worker', 'coordinator'), ('mcp', 'worker')):
            policy = by_kind_name[('AuthorizationPolicy', role)]
            self.assertEqual(policy['spec']['rules'][0]['from'][0]['source']['principals'],
                             ['cluster.local/ns/ioc-example-mas-demo/sa/' + caller])
        accounts = {o['metadata']['name'] for o in objects if o['kind'] == 'ServiceAccount'}
        self.assertTrue(set(workloads.ROLES) <= accounts)

    def test_shadi_render_leaves_hosts_and_policies_to_public_operator(self):
        objects = self.render('shadi')
        self.assertFalse(any(o['kind'] in {'NetworkPolicy', 'PeerAuthentication', 'AuthorizationPolicy'} for o in objects))
        deployments = {o['metadata']['name']: o for o in objects if o['kind'] == 'Deployment'}
        for role in workloads.ROLES:
            template = deployments['ioc-scale-demo-example-mas-' + role]['spec']['template']
            self.assertNotIn('istio.io/rev', template['metadata']['labels'])
            self.assertEqual(template['metadata']['annotations'], {'sidecar.istio.io/inject': 'false'})
            self.assertEqual([c['name'] for c in template['spec']['containers']], ['app'])
        self.assertFalse(any(name.endswith('-host') or name.endswith('-verifier') for name in deployments))


if __name__ == '__main__':
    unittest.main()
