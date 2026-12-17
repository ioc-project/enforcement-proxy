# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Opt-in real Helm/API regression; isolated namespace, zero workload replicas."""
from copy import deepcopy
import json
import os
import shutil
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / 'qualification/mini-kube/noa/runtime'))
import chart_values
import helm_deploy as helm
import run as driver


@unittest.skipUnless(os.getenv('TEST_NOA_HELM_KUBECONTEXT'),
                     'set TEST_NOA_HELM_KUBECONTEXT for the isolated Helm/API regression')
class HelmKubernetesLifecycleTest(unittest.TestCase):
    def setUp(self):
        self.cluster = driver.Cluster(os.environ['TEST_NOA_HELM_KUBECONTEXT'])
        namespace = {'apiVersion': 'v1', 'kind': 'Namespace', 'metadata': {
            'generateName': 'ioc-noa-helm-qualification-', 'labels': {'istio-injection': 'disabled'}}}
        self.namespace = json.loads(self.cluster.kubectl('create', '-f', '-', '-o', 'json',
                                                       data=json.dumps(namespace)))['metadata']['name']
        self.addCleanup(self.cleanup_namespace)
        temporary = tempfile.TemporaryDirectory(prefix='ioc-noa-helm-test-')
        self.addCleanup(temporary.cleanup)
        self.chart = Path(temporary.name)
        (self.chart / 'templates').mkdir()
        (self.chart / 'Chart.yaml').write_text('apiVersion: v2\nname: ioc-noa-repeat\nversion: 0.1.0\n')
        (self.chart / 'templates/workload.yaml').write_text('{{ toYaml .Values.fixture }}\n')

    def cleanup_namespace(self):
        driver.command('helm', 'uninstall', helm.RELEASE, '--kube-context', self.cluster.context,
                       '--namespace', self.namespace, '--ignore-not-found')
        self.cluster.kubectl('delete', 'namespace', self.namespace, '--wait=true', '--timeout=60s')

    def install(self, desired):
        with patch.object(helm.cli_runtime, 'DEMO', self.chart), \
             patch.object(helm, 'CHART', self.chart), patch.object(helm, 'NAMESPACE', self.namespace), \
             patch.object(chart_values, 'values', return_value={'workloads': {}, 'fixture': desired}):
            helm.install(self.cluster, driver.command)

    def get(self, kind, name):
        return json.loads(self.cluster.kubectl('-n', self.namespace, 'get', kind, name, '-o', 'json'))

    def test_repeated_install_preserves_operator_fields_and_updates_literal_env(self):
        _, objects = helm.render(driver.command, resolved=helm.release_values(
            chart_values.values(env={'DEMO_ADAPTER': 'envoy'})))
        desired = next(obj for obj in objects if obj['kind'] == 'Deployment'
                       and obj['metadata']['name'] == 'ioc-noa-schedule-agent')
        desired['metadata']['namespace'] = self.namespace
        desired['spec']['replicas'] = 0
        self.install(desired)
        name = desired['metadata']['name']
        original = self.get('deployment', name)
        pod = original['spec']['template']['spec']
        volumes = pod.get('volumes', []) + [{'name': 'ioc-plugin', 'emptyDir': {}}]
        containers = deepcopy(pod['containers'])
        containers[0].setdefault('volumeMounts', []).append({'name': 'ioc-plugin', 'mountPath': '/plugin'})
        init = {'name': 'ioc-plugin', 'image': 'registry.example/plugin:fixture',
                'volumeMounts': [{'name': 'ioc-plugin', 'mountPath': '/plugin'}]}
        injected = {'spec': {'template': {'metadata': {'annotations': {'ioc.cisco.com/fixture-owner': 'operator'}},
                                         'spec': {'volumes': volumes, 'containers': containers, 'initContainers': [init]}}}}
        self.cluster.kubectl('-n', self.namespace, 'patch', 'deployment', name,
                             '--type=merge', '--patch', json.dumps(injected))
        for changing_env in (False, True):
            if changing_env:
                container = desired['spec']['template']['spec']['containers'][0]
                entry = next(env for env in container['env'] if env['name'] == 'AI_GATEWAY_BASE_URL')
                entry.pop('value')
                entry['valueFrom'] = {'secretKeyRef': {'name': 'fixture-credentials', 'key': 'llm-base'}}
            self.install(desired)
            live = self.get('deployment', name)
            self.assertEqual(live['metadata']['uid'], original['metadata']['uid'])
            template = live['spec']['template']
            self.assertEqual(template['metadata']['annotations']['ioc.cisco.com/fixture-owner'], 'operator')
            pod = template['spec']
            observed_init = next(container for container in pod['initContainers'] if container['name'] == 'ioc-plugin')
            self.assertEqual(observed_init['image'], init['image'])
            self.assertEqual(observed_init['volumeMounts'], init['volumeMounts'])
            self.assertIn({'name': 'ioc-plugin', 'emptyDir': {}}, pod['volumes'])
            self.assertIn({'name': 'ioc-plugin', 'mountPath': '/plugin'}, pod['containers'][0]['volumeMounts'])
            if changing_env:
                entry = next(env for env in pod['containers'][0]['env'] if env['name'] == 'AI_GATEWAY_BASE_URL')
                self.assertNotIn('value', entry)
                self.assertIn('secretKeyRef', entry['valueFrom'])

    def test_gateway_identity_survives_adapter_switch_without_rbac(self):
        templates = self.chart / 'templates'
        (templates / 'workload.yaml').unlink()
        source = ROOT / 'deployments/helm/ioc-enforcement-proxy/templates'
        (templates / 'operator').mkdir()
        for name in ('_helpers.tpl', 'operator/_helpers.tpl', 'operator/openshell-rbac.yaml'):
            shutil.copyfile(source / name, templates / name)
        gateway = 'fixture-operator-openshell-gateway'
        def upgrade(native):
            driver.command('helm', 'upgrade', '--install', helm.RELEASE, str(self.chart),
                           '--kube-context', self.cluster.context, '-n', self.namespace,
                           '--set', 'fullnameOverride=fixture,operator.enabled=true,operator.installationID=fixture',
                           '--set', 'operator.workloadNamespaces[0]=' + self.namespace,
                           '--set', 'openshell.enabled=' + str(native).lower())
        def exists(kind):
            return bool(self.cluster.kubectl('-n', self.namespace, 'get', kind, gateway,
                                             '--ignore-not-found', '-o', 'name').strip())
        upgrade(False)
        self.assertFalse(exists('serviceaccount'))
        upgrade(True)
        uid = self.get('serviceaccount', gateway)['metadata']['uid']
        self.assertTrue(exists('rolebinding'))
        upgrade(False)
        self.assertEqual(self.get('serviceaccount', gateway)['metadata']['uid'], uid)
        self.assertFalse(exists('rolebinding'))
        self.assertFalse(exists('role'))
        upgrade(True)
        self.assertEqual(self.get('serviceaccount', gateway)['metadata']['uid'], uid)
        self.assertTrue(exists('rolebinding'))

    def test_unmarked_name_collision_leaves_resource_unowned(self):
        desired = {'apiVersion': 'v1', 'kind': 'ConfigMap',
                   'metadata': {'name': 'demo-state', 'namespace': self.namespace}, 'data': {'manual': 'preserve'}}
        self.cluster.kubectl('create', '-f', '-', data=json.dumps(desired))
        before = self.get('configmap', 'demo-state')
        with self.assertRaisesRegex(ValueError, 'ownership'):
            self.install(desired)
        self.assertEqual(self.get('configmap', 'demo-state'), before)


if __name__ == '__main__':
    unittest.main()
