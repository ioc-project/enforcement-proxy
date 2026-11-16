# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Local Helm contracts for the example MAS real CF/OXP platform; no cluster access."""
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

import yaml

ROOT = Path(__file__).resolve().parents[2]
DEMO = ROOT / 'demos/mini-kube/example-mas'
SPEC = importlib.util.spec_from_file_location('example_mas_k8s_cf_platform', DEMO / 'scripts/cf_platform.py')
platform = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(platform)


def render(values=None):
    with tempfile.TemporaryDirectory() as directory:
        path = Path(directory) / 'values.yaml'
        path.write_text(yaml.safe_dump(values or {}))
        output = subprocess.check_output([
            'helm', 'template', 'example-mas', str(DEMO / 'helm'),
            '--namespace', platform.NAMESPACE, '-f', str(path)], text=True)
    return [item for item in yaml.safe_load_all(output) if item]


class PlatformValuesTest(unittest.TestCase):
    def test_native_platform_selectors_and_explicit_image_override(self):
        values = platform.values(images={'oxp-norm': 'local/norm:qualified'}, env={
            'OXP_REGISTRY': 'registry.test/oxp', 'OXP_IMG_TAG': 'qualified',
            'CF_REGISTRY': 'registry.test/cf', 'CF_UI_TAG': 'qualified',
            'EMBEDDING_MAX_INFLIGHT_MESSAGES': '7',
            'RABBITMQ_PASSWORD': 'must-never-enter-public-values'})
        self.assertEqual(values['images']['oxp-norm'], 'local/norm:qualified')
        self.assertEqual(values['images']['oxp-analysis'], 'registry.test/oxp/oxp-worker-analysis:qualified')
        self.assertEqual(values['images']['mgmt-ui'], 'registry.test/cf/ioc-scale-cf-ui:qualified')
        self.assertEqual(values['platform']['workerEnvironment']['embedding']['MAX_INFLIGHT_MESSAGES'], '7')
        self.assertNotIn('must-never-enter-public-values', json.dumps(values))

    def test_demo_specific_selectors_have_no_noa_compatibility(self):
        values = platform.values(env={'EXAMPLE_K8S_IMAGE_RABBITMQ': 'local/broker:test',
                                     'EXAMPLE_K8S_ANALYSIS_WORKERS': 'false'})
        self.assertEqual(values['images']['rabbitmq'], 'local/broker:test')
        self.assertFalse(values['platform']['analysisWorkers'])
        self.assertFalse(any(key.startswith('oxp-') for key in values['images']))
        with self.assertRaisesRegex(ValueError, 'must be true or false'):
            platform.values(env={'EXAMPLE_K8S_ANALYSIS_WORKERS': 'invalid'})

    def test_custom_mce_config_is_read_from_owned_demo_or_explicit_file(self):
        with tempfile.TemporaryDirectory() as directory:
            config = Path(directory) / 'custom.yaml'
            config.write_text('engine: {max_workers: 2}\n')
            values = platform.values(env={'MCE_CONFIG_FILE': str(config)})
        self.assertEqual(values['platform']['configs']['mce_config.yaml'], 'engine: {max_workers: 2}\n')
        with self.assertRaises(FileNotFoundError):
            platform.values(env={'MCE_CONFIG_FILE': '/does/not/exist.yaml'})


@unittest.skipUnless(shutil.which('helm'), 'Helm is required for local chart contract checks')
class PlatformRenderTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.objects = render()
        cls.deployments = {item['metadata']['name']: item for item in cls.objects if item['kind'] == 'Deployment'}

    def test_real_stack_contains_workers_and_only_cf_management_ui(self):
        required = {'ioc-scale-db', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cfn-svc',
                    'ioc-scale-cf-demo-ce', 'ioc-scale-cf-mgmt-plane-ui',
                    'ioc-scale-oxp-api', 'ioc-scale-oxp-clickhouse', 'ioc-scale-oxp-neo4j',
                    'ioc-scale-oxp-redis', 'ioc-scale-oxp-rabbitmq', 'ioc-scale-oxp-otel-collector',
                    'ioc-scale-demo-example-mas-event-exporter'}
        required.update('ioc-scale-oxp-' + worker for worker in platform.WORKERS)
        self.assertTrue(required <= self.deployments.keys())
        rendered = json.dumps(self.objects).lower()
        for retired in ('noa', 'trip-planner', 'proxy-journal', 'llm-base', 'llm-key'):
            self.assertNotIn(retired, rendered)
        self.assertEqual(self.deployments['ioc-scale-cf-demo-ce']['spec']['replicas'], 0)
        self.assertFalse(any(item['kind'] == 'Secret' for item in self.objects))

    def test_config_mounts_persistent_claims_and_secret_references_resolve(self):
        configs = {item['metadata']['name']: item['data'] for item in self.objects if item['kind'] == 'ConfigMap'}
        claims = {item['metadata']['name']: item for item in self.objects if item['kind'] == 'PersistentVolumeClaim'}
        self.assertEqual(set(claims), {'ioc-scale-db-data', 'clickhouse-server-data', 'neo4j-data'})
        for claim in claims.values():
            self.assertEqual(claim['metadata']['annotations']['helm.sh/resource-policy'], 'keep')
        secret_keys = set()
        platform_names = set(self.deployments) - {'demo-registry', 'ioc-scale-demo-example-mas-coordinator',
                                                  'ioc-scale-demo-example-mas-worker', 'ioc-scale-demo-example-mas-mcp'}
        for name in platform_names:
            deployment = self.deployments[name]
            pod = deployment['spec']['template']['spec']
            for volume in pod.get('volumes', []):
                if 'configMap' in volume and not volume['configMap'].get('optional'):
                    self.assertIn(volume['configMap']['name'], configs)
                if 'persistentVolumeClaim' in volume:
                    self.assertIn(volume['persistentVolumeClaim']['claimName'], claims)
            for container in pod['containers'] + pod.get('initContainers', []):
                for entry in container.get('env', []):
                    ref = entry.get('valueFrom', {}).get('secretKeyRef')
                    if ref:
                        self.assertEqual(ref['name'], 'demo-credentials')
                        secret_keys.add(ref['key'])
        self.assertTrue({'db-user', 'db-password', 'ch-user', 'ch-password', 'neo4j-password',
                         'rabbitmq-user', 'rabbitmq-password', 'nextauth-secret'} <= secret_keys)
        self.assertEqual(json.loads(configs['demo-configs']['config.json']), {'rules': [], 'content_rules': []})
        self.assertNotIn('execution.py', configs['demo-configs'])
        self.assertNotIn('ingress.py', configs['demo-configs'])

    def test_initialization_is_bounded_content_addressed_and_schema_gated(self):
        jobs = [item for item in self.objects if item['kind'] == 'Job']
        self.assertEqual(len(jobs), 3)
        for job in jobs:
            self.assertEqual(job['spec']['activeDeadlineSeconds'], 900)
            self.assertEqual(job['spec']['backoffLimit'], 2)
        changed = render({'platform': {'configs': {'init-postgres.sh': '# changed initialization\n'}}})
        self.assertNotEqual({item['metadata']['name'] for item in jobs},
                            {item['metadata']['name'] for item in changed if item['kind'] == 'Job'})
        for worker in platform.WORKERS:
            pod = self.deployments['ioc-scale-oxp-' + worker]['spec']['template']['spec']
            wait = next(container for container in pod['initContainers'] if container['name'] == 'wait-schema')
            self.assertEqual(wait['command'][-1], 'schema')

    def test_worker_disable_and_stack_disable_leave_no_unowned_platform(self):
        disabled = render(platform.values(env={'EXAMPLE_K8S_ANALYSIS_WORKERS': 'false'}))
        names = {item['metadata']['name'] for item in disabled if item['kind'] == 'Deployment'}
        self.assertFalse(any('ioc-scale-oxp-' + worker in names for worker in platform.WORKERS))
        broker = next(item for item in disabled if item['kind'] == 'Job' and item['metadata']['name'].startswith('oxp-rabbitmq-init-'))
        self.assertTrue(broker['spec']['suspend'])
        self.assertEqual(render({'stack': {'enabled': False}, 'registry': {'enabled': False}}), [])

    def test_canonical_mas_reaches_cognition_store_probe_and_ce_state(self):
        objects = render({'mas': {'id': 'canonical-mas'}, 'workloads': {'ioc-scale-cf-demo-ce': {'replicas': 1}}})
        api = next(item for item in objects if item['kind'] == 'Deployment' and item['metadata']['name'] == 'ioc-scale-oxp-api')
        self.assertEqual(api['spec']['template']['spec']['containers'][0]['readinessProbe']['httpGet']['path'],
                         '/api/v1/cognition-store/findings?mas_id=canonical-mas&limit=1')
        state = next(item for item in objects if item['kind'] == 'ConfigMap' and item['metadata']['name'] == 'demo-state')
        self.assertEqual(state['data']['mas-id'], 'canonical-mas')


if __name__ == '__main__':
    unittest.main()
