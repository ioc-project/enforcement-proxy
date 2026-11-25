# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Rendered SCOPE integration contracts; no live services are started."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
API_IMAGE = 'ghcr.io/ioc-project/container-images/scope-cognition-fabric-ioc-analytics-api:test'


class ScopeDeploymentTest(unittest.TestCase):
    def test_all_platform_charts_disable_scope_and_legacy_reload(self):
        for chart in ('demos/mini-kube/noa/helm', 'demos/mini-kube/example-mas/helm',
                      'cli/src/ioc_scaling/assets/platform/helm'):
            with self.subTest(chart=chart):
                result = subprocess.run(
                    ['helm', 'template', 'scope-test', str(ROOT / chart),
                     '--set-string', 'images.oxp=' + API_IMAGE],
                    capture_output=True, text=True, check=True)
                api = next(o for o in yaml.safe_load_all(result.stdout)
                           if o and o['kind'] == 'Deployment'
                           and o['spec']['template']['metadata']['labels'].get('app') == 'oxp-api')
                container = api['spec']['template']['spec']['containers'][0]
                env = {e['name']: e.get('value') for e in container['env']}
                self.assertEqual(container['image'], API_IMAGE)
                self.assertEqual(env['SCOPE_API_RELOAD'], 'false')
                self.assertEqual(env['OXP_API_RELOAD'], 'false')
                self.assertEqual(container['ports'][0]['containerPort'], 8000)

    def test_example_mas_compose_disables_scope_and_legacy_reload(self):
        root = ROOT / 'demos/docker-compose/example-mas'
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / 'compose.yaml'
            base.write_text(yaml.safe_dump({'services': {
                name: {'image': 'fixture', 'healthcheck': {'test': ['CMD', 'true']}}
                for name in ('oxp-api', 'clickhouse-server', 'otel-collector', 'ioc-scale-cf-demo-ce')
            }}))
            result = subprocess.run(
                ['docker', 'compose', '--project-name', 'scope-test', '--env-file', '/dev/null',
                 '-f', str(base), '-f', str(root / 'compose/compose.platform.yaml'),
                 'config', '--format', 'json'], capture_output=True, text=True, check=True,
                env={'PATH': os.environ['PATH'], 'DEMO_ROOT': str(root),
                     'SCOPE_ANALYTICS_API_IMAGE': API_IMAGE})
            api = json.loads(result.stdout)['services']['oxp-api']
            self.assertEqual(api['image'], API_IMAGE)
            self.assertEqual(api['environment']['SCOPE_API_RELOAD'], 'false')
            self.assertEqual(api['environment']['OXP_API_RELOAD'], 'false')
