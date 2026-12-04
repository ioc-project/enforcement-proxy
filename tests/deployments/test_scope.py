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
                           and o['spec']['template']['metadata']['labels'].get('app') == 'ioc-analytics-api')
                container = api['spec']['template']['spec']['containers'][0]
                env = {e['name']: e.get('value') for e in container['env']}
                self.assertEqual(container['image'], API_IMAGE)
                self.assertEqual(env['SCOPE_API_RELOAD'], 'false')
                self.assertEqual(env['OXP_API_RELOAD'], 'false')
                self.assertEqual(container['ports'][0]['containerPort'], 8000)

    def test_demo_charts_forward_one_scope_endpoint_to_both_ce_versions(self):
        for demo in ('noa', 'example-mas'):
            chart = ROOT / 'demos/mini-kube' / demo / 'helm'
            for overrides, expected in (
                ({}, 'http://ioc-analytics-api:8000'),
                ({'OXP_API_URL': 'http://old'}, 'http://old'),
                ({'OXP_API_URL': 'http://old', 'SCOPE_API_URL': 'http://new'}, 'http://new'),
            ):
                with self.subTest(demo=demo, overrides=overrides):
                    args = ['helm', 'template', 'test', str(chart), '--show-only',
                            'templates/infra-ioc-scale-cf-demo-ce.yaml']
                    for key, value in overrides.items():
                        args.extend(['--set-string', f'ceEnvironment.{key}={value}'])
                    objects = yaml.safe_load_all(subprocess.check_output(args, text=True))
                    deployment = next(obj for obj in objects if obj['kind'] == 'Deployment')
                    container = deployment['spec']['template']['spec']['containers'][0]
                    env = {item['name']: item.get('value') for item in container['env']}
                    self.assertEqual(env['SCOPE_API_URL'], expected)
                    self.assertEqual(env['OXP_API_URL'], expected)

    def test_example_mas_compose_disables_scope_and_legacy_reload(self):
        root = ROOT / 'demos/docker-compose/example-mas'
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / 'compose.yaml'
            base.write_text(yaml.safe_dump({'services': {
                name: {'image': 'fixture', 'healthcheck': {'test': ['CMD', 'true']}}
                for name in ('ioc-analytics-api', 'clickhouse-server', 'otel-collector', 'ioc-scale-cf-demo-ce')
            }}))
            result = subprocess.run(
                ['docker', 'compose', '--project-name', 'scope-test', '--env-file', '/dev/null',
                 '-f', str(base), '-f', str(root / 'compose/compose.platform.yaml'),
                 '--profile', 'demo-ce', 'config', '--format', 'json'], capture_output=True, text=True, check=True,
                env={'PATH': os.environ['PATH'], 'DEMO_ROOT': str(root),
                     'SCOPE_API_IMAGE': API_IMAGE, 'SCOPE_ANALYTICS_API_IMAGE': 'legacy:ignored',
                     'SCOPE_API_URL': 'http://external:8000', 'OXP_API_URL': 'http://ignored:8000'})
            services = json.loads(result.stdout)['services']
            ce = services['ioc-scale-cf-demo-ce']['environment']
            self.assertEqual(ce['SCOPE_API_URL'], 'http://external:8000')
            self.assertEqual(ce['OXP_API_URL'], ce['SCOPE_API_URL'])
            api = services['ioc-analytics-api']
            self.assertEqual(api['image'], API_IMAGE)
            self.assertEqual(api['environment']['SCOPE_API_RELOAD'], 'false')
            self.assertEqual(api['environment']['OXP_API_RELOAD'], 'false')


class ScopeCF139ContractTest(unittest.TestCase):
    def test_platform_charts_run_only_norm_and_export_events(self):
        for chart in ('demos/mini-kube/noa/helm', 'demos/mini-kube/example-mas/helm',
                      'cli/src/ioc_scaling/assets/platform/helm'):
            with self.subTest(chart=chart):
                result = subprocess.run(['helm', 'template', 'scope-test', str(ROOT / chart)],
                                        capture_output=True, text=True, check=True)
                objects = [o for o in yaml.safe_load_all(result.stdout) if o]
                apps = {o['spec']['template']['metadata']['labels']['app']: o
                        for o in objects if o['kind'] == 'Deployment'}
                self.assertNotIn('redis', apps)
                for app, required in {
                    'ioc-scale-cfn-svc': {'HEARTBEAT_INTERVAL_SECONDS': '5', 'LOG_LEVEL': 'INFO'},
                    'ioc-scale-cf-mgmt-svc': {'CFN_DEV_MODE': 'false', 'LOG_LEVEL': 'INFO',
                                              'CE_MONITOR_CHECK_INTERVAL_SECONDS': '1',
                                              'CE_OFFLINE_THRESHOLD_SECONDS': '3'},
                }.items():
                    pod = apps[app]['spec']['template']['spec']
                    env = {e['name']: e.get('value') for e in pod['containers'][0]['env']}
                    self.assertEqual({key: env[key] for key in required}, required)
                    self.assertIn('postgres:16-alpine', [c['image'] for c in pod['initContainers']])
                self.assertNotIn('oxp-api', set(apps))
                self.assertTrue({'ioc-analytics-api', 'norm', 'event-exporter'} <= apps.keys())
                for retired in ('embedding', 'mce', 'grouping', 'hierarchical-grouping',
                                'analysis', 'decision-block', 'stateful-eval'):
                    self.assertNotIn(retired, apps)
                for app, image in (('ioc-analytics-api', 'scope-cognition-fabric-ioc-analytics-api'),
                                   ('norm', 'scope-norm-worker'),
                                   ('event-exporter', 'scope-cognition-fabric-event-exporter')):
                    container = apps[app]['spec']['template']['spec']['containers'][0]
                    self.assertTrue(container['image'].startswith(
                        'ghcr.io/ioc-project/container-images/' + image + ':'), container['image'])
                env = {e['name']: e.get('value') for e in
                       apps['ioc-analytics-api']['spec']['template']['spec']['containers'][0]['env']}
                self.assertEqual(env['SCOPE_ENABLE_COGNITION_FABRIC_ENDPOINTS'], 'true')
                self.assertEqual(env['CACHE_ENABLED'], 'false')
                self.assertEqual(env['POSTGRES_PORT'], '5432')
                self.assertEqual(env['CLICKHOUSE_DATABASE'], 'default')
                claims = {o['metadata']['name'] for o in objects if o['kind'] == 'PersistentVolumeClaim'}
                self.assertTrue({'clickhouse-data' if chart.startswith('cli/') else 'clickhouse-server-data', 'neo4j-data', 'ioc-scale-db-data'} <= claims)

    def test_example_overlay_matches_real_cf139_compose(self):
        fixture = ROOT / 'tests/deployments/fixtures/cf139'
        demo = ROOT / 'demos/docker-compose/example-mas'
        with tempfile.TemporaryDirectory() as directory:
            checkout = Path(directory)
            (checkout / 'deploy').mkdir()
            compose = checkout / 'deploy/compose.yaml'
            compose.write_bytes((fixture / 'compose.yaml').read_bytes())
            env_file = checkout / '.env'
            env_file.write_bytes((fixture / 'env.sample').read_bytes())
            result = subprocess.run(
                ['docker', 'compose', '--project-name', 'scope-test', '--env-file', str(env_file),
                 '-f', str(compose), '-f', str(demo / 'compose/compose.platform.yaml'),
                 '--profile', 'demo-ce', 'config', '--format', 'json'],
                capture_output=True, text=True, check=True,
                env={'PATH': os.environ['PATH'], 'DEMO_ROOT': str(demo)})
        config = json.loads(result.stdout)
        services = config['services']
        self.assertNotIn('oxp-api', services)
        self.assertIn('scope-clickhouse-init', services)
        self.assertIn('scope-rabbitmq-init', services)
        self.assertIn('/scope-cognition-fabric-event-exporter:', services['event-exporter']['image'])
        mounts = services['event-exporter']['volumes']
        self.assertEqual([v['target'] for v in mounts], ['/config.yaml'])
        self.assertTrue(mounts[0]['source'].endswith('/config/telemetry/event-rules.yaml'))
        self.assertEqual(services['event-exporter']['environment']['CONFIG_FILE'], '/config.yaml')
        ce = services['ioc-scale-cf-demo-ce']['environment']
        self.assertEqual(ce['SCOPE_API_URL'], 'http://ioc-analytics-api:8000')
        self.assertEqual(ce['OXP_API_URL'], ce['SCOPE_API_URL'])
        self.assertIn('oxp_clickhouse_data', config['volumes'])
