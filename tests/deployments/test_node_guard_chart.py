# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Offline installation contracts for both shipped node guard charts."""
import json
from pathlib import Path
import subprocess
import unittest

import yaml

ROOT = Path(__file__).resolve().parents[2]
CHARTS = (
    ROOT / 'deployments/helm/ioc-enforcement-proxy',
    ROOT / 'cli/src/ioc_scaling/assets/proxy/deployments/helm/ioc-enforcement-proxy',
)


class NodeGuardChartTests(unittest.TestCase):
    def render(self, chart, release='test', namespace='ioc-enforcement'):
        guard = {
            'enabled': True,
            'image': 'registry.example/guard@sha256:' + 'a' * 64,
            'signingSecret': 'guard-signing',
            'conflist': '10-calico.conflist',
            'transportImages': ['registry.example/proxy@sha256:' + 'b' * 64],
            'installerImages': ['registry.example/installer@sha256:' + 'c' * 64],
        }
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
