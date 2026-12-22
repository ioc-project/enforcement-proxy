# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Rendered SCOPE integration contracts; no live services are started."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
API_IMAGE = 'ghcr.io/ioc-project/container-images/scope-cognition-fabric-ioc-analytics-api:test'
CE_ENDPOINT_CASES = (
    ({'OXP_API_URL': 'http://old'}, 'http://old'),
    ({'OXP_API_URL': 'http://old', 'SCOPE_API_URL': 'http://new'}, 'http://new'),
    ({'SCOPE_API_URL': ''}, ''),
    ({'OXP_API_URL': 'http://old', 'SCOPE_API_URL': ''}, ''),
)


class ScopeDeploymentTest(unittest.TestCase):
    def test_all_platform_charts_disable_scope_and_legacy_reload(self):
        for chart in ('qualification/mini-kube/noa/helm', 'qualification/mini-kube/example-mas/helm',
                      'qualification/infra/assets/platform/helm'):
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
        for demo, modules in (('noa', 'runtime'), ('example-mas', 'scripts')):
            root = ROOT / 'qualification/mini-kube' / demo
            for overrides, expected in (({}, 'http://ioc-scope-api:8000'), *CE_ENDPOINT_CASES):
                with self.subTest(demo=demo, overrides=overrides):
                    values = subprocess.check_output([
                        sys.executable, '-c', 'import json, sys, chart_values; '
                        'json.dump(chart_values.values(env=json.load(sys.stdin)), sys.stdout)',
                    ], input=json.dumps(overrides), cwd=root / modules, text=True)
                    args = ['helm', 'template', 'test', str(root / 'helm'), '--show-only',
                            'templates/infra-ioc-scale-cf-demo-ce.yaml', '-f', '-']
                    objects = yaml.safe_load_all(subprocess.check_output(args, input=values, text=True))
                    deployment = next(obj for obj in objects if obj['kind'] == 'Deployment')
                    container = deployment['spec']['template']['spec']['containers'][0]
                    env = {item['name']: item.get('value') for item in container['env']}
                    self.assertEqual(env['SCOPE_API_URL'], expected)
                    self.assertEqual(env['OXP_API_URL'], expected)

    def test_example_mas_compose_disables_scope_and_legacy_reload(self):
        root = ROOT / 'qualification/docker-compose/example-mas'
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / 'compose.yaml'
            base.write_text(yaml.safe_dump({'services': {
                name: {'image': 'fixture', 'healthcheck': {'test': ['CMD', 'true']}}
                for name in ('ioc-analytics-api', 'clickhouse-server', 'otel-collector', 'ioc-scale-cf-demo-ce',
                             'ioc-scale-db', 'ioc-scale-db-init', 'ioc-scale-cf-mgmt-svc',
                             'ioc-scale-cf-mgmt-plane-ui', 'ioc-scale-cfn-svc', 'rabbitmq', 'neo4j',
                             'norm', 'scope-clickhouse-init', 'scope-rabbitmq-init')
            }}))
            args = ['docker', 'compose', '--project-name', 'scope-test', '--env-file', '/dev/null',
                    '-f', str(base), '-f', str(root / 'compose/compose.platform.yaml'),
                    '--profile', 'demo-ce', 'config', '--format', 'json']
            env = {'PATH': os.environ['PATH'], 'DEMO_ROOT': str(root),
                   'SCOPE_API_IMAGE': API_IMAGE, 'SCOPE_ANALYTICS_API_IMAGE': 'legacy:ignored'}
            for overrides, expected in (({}, 'http://ioc-analytics-api:8000'), *CE_ENDPOINT_CASES):
                with self.subTest(overrides=overrides):
                    result = subprocess.run(args, env={**env, **overrides}, capture_output=True, text=True, check=True)
                    services = json.loads(result.stdout)['services']
                    ce = services['ioc-scale-cf-demo-ce']['environment']
                    self.assertEqual(ce['SCOPE_API_URL'], expected)
                    self.assertEqual(ce['OXP_API_URL'], expected)
                    api = services['ioc-analytics-api']
                    self.assertEqual(api['image'], API_IMAGE)
                    self.assertEqual(api['environment']['SCOPE_API_RELOAD'], 'false')
                    self.assertEqual(api['environment']['OXP_API_RELOAD'], 'false')


class ScopeCF139ContractTest(unittest.TestCase):
    def test_retired_cache_settings_cannot_reenable_redis(self):
        for chart in ('qualification/mini-kube/noa/helm', 'qualification/mini-kube/example-mas/helm',
                      'qualification/infra/assets/platform/helm'):
            with self.subTest(chart=chart):
                rendered = subprocess.check_output([
                    'helm', 'template', 'upgrade', str(ROOT / chart),
                    '--set-string', 'environment.CACHE_ENABLED=true',
                    '--set-string', 'environment.CACHE_REDIS_URL=redis://redis:6379/0',
                ], text=True)
                objects = [obj for obj in yaml.safe_load_all(rendered) if obj]
                self.assertFalse(any(obj['kind'] == 'Service' and obj['metadata']['name'] == 'redis'
                                     for obj in objects))
                deployments = {obj['spec']['template']['metadata']['labels']['app']: obj
                               for obj in objects if obj['kind'] == 'Deployment'}
                self.assertNotIn('redis', deployments)
                container = deployments['ioc-analytics-api']['spec']['template']['spec']['containers'][0]
                env = {item['name']: item.get('value') for item in container['env']}
                self.assertEqual(env['CACHE_ENABLED'], 'false')

    def test_demo_launcher_scope_db_override_is_scoped_to_analytics(self):
        for demo, modules in (('noa', 'runtime'), ('example-mas', 'scripts')):
            with self.subTest(demo=demo):
                root = ROOT / 'qualification/mini-kube' / demo
                # Each launcher has its own modules named settings and chart_values.
                values = subprocess.check_output([
                    sys.executable, '-c',
                    'import chart_values, json; print(json.dumps(chart_values.values('
                    'env={"SCOPE_POSTGRES_DB": "custom_store"})))',
                ], cwd=root / modules, text=True)
                rendered = subprocess.check_output(
                    ['helm', 'template', 'review', str(root / 'helm'), '-f', '-'], input=values, text=True)
                databases = {}
                for obj in yaml.safe_load_all(rendered):
                    if obj and obj['kind'] == 'Deployment':
                        pod = obj['spec']['template']
                        for item in pod['spec']['containers'][0].get('env', []):
                            if item['name'] == 'POSTGRES_DB':
                                databases[pod['metadata']['labels']['app']] = item['value']
                self.assertEqual(databases, {'ioc-scale-db': 'ioc-scale-db',
                                             'ioc-scale-cf-mgmt-svc': 'cfn_mgmt',
                                             'ioc-analytics-api': 'custom_store'})

    def test_platform_charts_run_only_norm_and_export_events(self):
        for chart in ('qualification/mini-kube/noa/helm', 'qualification/mini-kube/example-mas/helm',
                      'qualification/infra/assets/platform/helm'):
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
                                              'CE_MONITOR_CHECK_INTERVAL_SECONDS': '1'},
                }.items():
                    pod = apps[app]['spec']['template']['spec']
                    env = {e['name']: e.get('value') for e in pod['containers'][0]['env']}
                    self.assertEqual({key: env[key] for key in required}, required)
                    self.assertEqual(env['CE_PROBE_INTERVAL_SECONDS'], '2')
                    self.assertEqual(env['CE_PROBE_TIMEOUT_SECONDS'], '1')
                    self.assertEqual(env['CE_OFFLINE_THRESHOLD_SECONDS'], '6')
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
                self.assertTrue({'clickhouse-data' if chart.startswith('qualification/infra/') else 'clickhouse-server-data', 'neo4j-data', 'ioc-scale-db-data'} <= claims)

    def test_example_overlay_matches_real_cf139_compose(self):
        fixture = ROOT / 'tests/deployments/fixtures/cf139'
        demo = ROOT / 'qualification/docker-compose/example-mas'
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
