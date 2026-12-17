# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Offline installation contracts for both shipped node guard charts."""
import json
from pathlib import Path
import subprocess
import shutil
import tempfile
import unittest
from unittest.mock import Mock, patch

import yaml

ROOT = Path(__file__).resolve().parents[2]
CHARTS = (
    ROOT / 'deployments/helm/ioc-enforcement-proxy',
    ROOT / 'cli/src/ioc_proxy_cli/assets/proxy/deployments/helm/ioc-enforcement-proxy',
)


class NodeGuardChartTests(unittest.TestCase):
    def render(self, chart, release='test', namespace='ioc-enforcement', **overrides):
        guard = {
            'enabled': True,
            'image': 'registry.example/guard@sha256:' + 'a' * 64,
            'signingSecret': 'guard-signing',
            'conflist': '10-calico.conflist',
            'transportImages': ['registry.example/proxy@sha256:' + 'b' * 64],
            'installerImages': ['registry.example/installer@sha256:' + 'c' * 64],
        }
        guard.update(overrides)
        result = subprocess.run([
            'helm', 'template', release, str(chart), '--namespace', namespace,
            '-f', str(chart / 'tests/operator-values.yaml'),
            '--set-json', 'operator.workloadNamespaces=["ioc-enforcement"]',
            '--set-json', 'nodeGuard=' + json.dumps(guard),
        ], text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        return [obj for obj in yaml.safe_load_all(result.stdout) if obj]

    def test_owner_is_bound_to_release_and_namespace_in_both_charts(self):
        for chart in CHARTS:
            owners = set()
            for release, namespace in (('test', 'ioc-enforcement'), ('other', 'ioc-enforcement'), ('test', 'other')):
                docs = self.render(chart, release=release, namespace=namespace)
                config = next(obj for obj in docs
                              if obj['kind'] == 'ConfigMap' and 'plugin.json' in obj.get('data', {}))
                owner = json.loads(config['data']['plugin.json'])['owner']
                self.assertEqual(owner, f'{namespace}/{release}')
                owners.add(owner)
            self.assertEqual(len(owners), 3)

    def test_operator_waits_for_exact_node_guard_revision_with_get_only_access(self):
        for chart in CHARTS:
            with self.subTest(chart=chart):
                docs = self.render(chart)
                guard = next(obj for obj in docs if obj['kind'] == 'DaemonSet')
                name = guard['metadata']['name']
                key = 'ioc.cisco.com/node-guard-revision'
                revision = guard['spec']['template']['metadata']['annotations'][key]
                self.assertRegex(revision, r'^[0-9a-f]{64}$')
                operator = next(c for obj in docs if obj['kind'] == 'Deployment'
                                for c in obj['spec']['template']['spec']['containers'] if c['name'] == 'operator')
                env = {item['name']: item.get('value') for item in operator['env']}
                self.assertEqual(env['NODE_GUARD_DAEMONSET'], name)
                self.assertEqual(env['NODE_GUARD_REVISION'], revision)
                role = next(obj for obj in docs if obj['kind'] == 'Role'
                            and obj['metadata']['name'].endswith('-catalog-reader'))
                grants = [r for r in role['rules'] if 'daemonsets' in r['resources']]
                self.assertEqual(grants, [{'apiGroups': ['apps'], 'resources': ['daemonsets'],
                                           'resourceNames': [name], 'verbs': ['get']}])
                changed = next(obj for obj in self.render(chart, conflist='20-test.conflist')
                               if obj['kind'] == 'DaemonSet')
                self.assertNotEqual(changed['spec']['template']['metadata']['annotations'][key], revision)

    def test_installer_can_bootstrap_inside_a_guarded_namespace(self):
        for chart in CHARTS:
            with self.subTest(chart=chart):
                docs = self.render(chart)
                guard = next(obj for obj in docs if obj['kind'] == 'DaemonSet')
                config = next(obj for obj in docs
                              if obj['kind'] == 'ConfigMap' and 'plugin.json' in obj.get('data', {}))
                namespaces = json.loads(config['data']['plugin.json'])['namespaces']
                self.assertIn(guard['metadata']['namespace'], namespaces)
                pod = guard['spec']['template']['spec']
                # Host networking avoids authenticating with the deleted installer's
                # token through CNI before this replacement can refresh that token.
                self.assertIs(pod.get('hostNetwork'), True)
                self.assertEqual(pod.get('dnsPolicy'), 'ClusterFirstWithHostNet')

    def test_release_rollout_selector_includes_the_node_guard(self):
        for chart in CHARTS:
            with self.subTest(chart=chart):
                docs = self.render(chart)
                # Match the release selector used by the generic Minikube wait command.
                selected = {obj['metadata']['name'] for obj in docs
                            if obj['kind'] in ('Deployment', 'DaemonSet')
                            and obj['metadata'].get('labels', {}).get('app.kubernetes.io/instance') == 'test'}
                self.assertIn('test-ioc-enforcement-proxy-node-guard', selected)
                self.assertIn('ioc-enforcement-proxy-operator', selected)

    def test_config_is_immutable_versioned_and_changes_pod_at_fixed_image(self):
        for chart in CHARTS:
            with self.subTest(chart=chart):
                docs = self.render(chart)
                changed = self.render(chart, dnsIPs=['10.96.0.10'])
                config = next(o for o in docs if o['kind'] == 'ConfigMap' and 'plugin.json' in o.get('data', {}))
                old_name = 'test-ioc-enforcement-proxy-node-guard'
                self.assertNotEqual(config['metadata']['name'], old_name)
                self.assertTrue(config['immutable'])
                pod = next(o['spec']['template'] for o in docs if o['kind'] == 'DaemonSet')
                new_pod = next(o['spec']['template'] for o in changed if o['kind'] == 'DaemonSet')
                self.assertNotEqual(pod, new_pod)
                self.assertEqual(pod['spec']['containers'][0]['image'], new_pod['spec']['containers'][0]['image'])
                self.assertEqual(pod['metadata']['annotations']['ioc.cisco.com/node-guard-ownership'], 'cluster-v1')
                self.assertEqual(next(v for v in pod['spec']['volumes'] if v['name'] == 'settings')['configMap']['name'],
                                 config['metadata']['name'])
                command = pod['spec']['containers'][0]['command']
                main = Mock()
                with patch('runpy.run_path', return_value={'main': main}), self.assertRaisesRegex(SystemExit, 'incompatible'):
                    exec(command[2], {})
                main.assert_not_called()
                with patch('runpy.run_path', return_value={'main': main, 'OWNERSHIP_PROTOCOL': 'cluster-v1'}):
                    exec(command[2], {})
                main.assert_called_once()

    def test_cluster_claim_rbac_is_create_and_exact_get_only(self):
        for chart in CHARTS:
            docs = self.render(chart)
            role = next(o for o in docs if o['kind'] == 'Role' and o['metadata']['namespace'] == 'kube-system')
            self.assertEqual(role['rules'], [
                {'apiGroups': ['coordination.k8s.io'], 'resources': ['leases'],
                 'resourceNames': ['ioc-node-guard-owner'], 'verbs': ['get']},
                {'apiGroups': ['coordination.k8s.io'], 'resources': ['leases'], 'verbs': ['create']},
            ])
            self.assertFalse(any(o['kind'] == 'Lease' for o in docs))
            other = self.render(chart, namespace='other')
            other_role = next(o for o in other if o['kind'] == 'Role' and o['metadata']['namespace'] == 'kube-system')
            self.assertNotEqual(role['metadata']['name'], other_role['metadata']['name'])

    def test_migration_requires_both_legacy_daemonsets_and_pods_to_drain(self):
        for chart in CHARTS:
            # Exercise the exact lookup-result validator without a live cluster.
            with tempfile.TemporaryDirectory() as directory:
                target = Path(directory) / 'chart'
                shutil.copytree(chart, target)
                (target / 'templates/migration-test.yaml').write_text(
                    '{{ include "nodeGuard.requireDrainedLegacy" .Values.migrationObjects }}')
                for kind in ('DaemonSet', 'Pod'):
                    for current in (False, True):
                        obj = {'kind': kind, 'metadata': {'labels': {'app.kubernetes.io/component': 'ioc-node-guard'}}}
                        if current:
                            obj['metadata']['annotations'] = {'ioc.cisco.com/node-guard-ownership': 'cluster-v1'}
                        result = subprocess.run(['helm', 'template', 'test', str(target),
                                                 '-f', str(target / 'tests/operator-values.yaml'),
                                                 '--set-json', 'migrationObjects=' + json.dumps([obj])],
                                                text=True, capture_output=True)
                        if current:
                            self.assertEqual(result.returncode, 0, result.stderr)
                        else:
                            self.assertNotEqual(result.returncode, 0)
                            self.assertIn('Drain and retire all legacy', result.stderr)
