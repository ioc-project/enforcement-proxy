"""Offline contracts for the full Compose-equivalent OXP platform."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import Mock

ROOT = Path(__file__).resolve().parents[1]
DEMO = ROOT / 'demos/mini-kube/noa'
spec = importlib.util.spec_from_file_location('cf_platform', DEMO / 'runtime/cf_platform.py')
platform = importlib.util.module_from_spec(spec)
spec.loader.exec_module(platform)


class PlatformTest(unittest.TestCase):
    def test_broker_recreates_bridge_on_every_start_without_waiting_for_workers(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            admin = root / 'rabbitmqadmin'
            admin.write_text('#!/bin/sh\n'
                'printf "%s\\n" "$*" >> "$CALLS"\n'
                'if [ ! -f "$STATE.online" ]; then touch "$STATE.online"; exit 1; fi\n'
                'case "$*" in\n'
                '  *"declare exchange"*) touch "$STATE.exchange" ;;\n'
                '  *"declare queue"*) touch "$STATE.queue" ;;\n'
                '  *"declare binding"*) test -f "$STATE.exchange" && test -f "$STATE.queue" && touch "$STATE.binding" ;;\n'
                '  *) exit 1 ;;\n'
                'esac\n')
            admin.chmod(0o755)
            sleep = root / 'sleep'
            sleep.write_text('#!/bin/sh\nexit 0\n')
            sleep.chmod(0o755)
            for boot in ('first', 'restart'):
                env = dict(os.environ, PATH=directory + os.pathsep + os.environ['PATH'],
                    CALLS=str(root / 'calls'), STATE=str(root / boot),
                    RABBITMQ_HOST='127.0.0.1', RABBITMQ_MANAGEMENT_PORT='15672',
                    RABBITMQ_USER='demo', RABBITMQ_PASSWORD='test-only')
                result = subprocess.run(['sh', str(DEMO / 'platform/init-oxp-rabbitmq.sh')], env=env,
                                        capture_output=True, text=True, timeout=10)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertTrue((root / (boot + '.binding')).exists(), 'Bridge missing after ' + boot)
            self.assertNotIn('list queues', (root / 'calls').read_text())
            self.assertEqual((root / 'calls').read_text().count('declare exchange'), 4)

    def test_broker_start_hook_has_local_credentials_and_mounted_initializer(self):
        broker = next(o for o in self.objects() if o['kind'] == 'Deployment' and o['metadata']['name'] == 'rabbitmq')
        pod = broker['spec']['template']['spec']
        container = pod['containers'][0]
        self.assertEqual(container['lifecycle']['postStart']['exec']['command'], ['sh', '/scripts/init-oxp-rabbitmq.sh'])
        env = {e['name']: e for e in container['env']}
        self.assertEqual(env['RABBITMQ_HOST']['value'], '127.0.0.1')
        self.assertEqual(env['RABBITMQ_PASSWORD']['valueFrom']['secretKeyRef']['key'], 'rabbitmq-password')
        self.assertTrue(any(m['mountPath'] == '/scripts' and m.get('readOnly') for m in container['volumeMounts']))

    def objects(self):
        return platform.values(env={})['platformObjects']

    def test_complete_platform_and_no_secrets_in_manifests(self):
        objects = self.objects()
        deployments = {o['metadata']['name']: o for o in objects if o['kind'] == 'Deployment'}
        self.assertEqual(set(deployments), set(platform.WORKERS) | {'rabbitmq', 'ioc-scale-cf-mgmt-plane-ui'})
        self.assertFalse(any(o['kind'] == 'Secret' for o in objects))
        for worker in platform.WORKERS:
            pod = deployments[worker]['spec']['template']['spec']
            self.assertNotIn('nodeSelector', pod)
            container = pod['containers'][0]
            env = {e['name']: e for e in container['env']}
            self.assertEqual(env['API_BASE_URL']['value'], 'http://oxp-api:8000')
            self.assertEqual(env['RABBITMQ_PASSWORD']['valueFrom']['secretKeyRef']['key'], 'rabbitmq-password')
            self.assertNotIn('readinessProbe', container)
            self.assertEqual(container['envFrom'], [{'secretRef': {'name': 'demo-worker-env', 'optional': True}}])

    def test_image_selectors_match_compose_and_explicit_override(self):
        images = platform.image_sources({'CF_REGISTRY': 'registry.example/cf', 'CF_UI_TAG': 'v2', 'OXP_REGISTRY': 'registry.example/oxp', 'OXP_IMG_TAG': 'v3', 'NOA_K8S_IMAGE_OXP_NORM': 'override/norm@sha256:abc'})
        self.assertEqual(images['mgmt-ui'], 'registry.example/cf/ioc-scale-cf-ui:v2')
        self.assertEqual(images['oxp-embedding'], 'registry.example/oxp/oxp-worker-embedding:v3')
        self.assertEqual(images['oxp-norm'], 'override/norm@sha256:abc')

    def test_custom_mce_config_is_relative_to_cf_compose_directory(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'configs').mkdir()
            (root / 'configs/mce.yaml').write_text('engine:\n  max_workers: 2\n')
            values = platform.values(env={'DEMO_CFN_DEPLOYMENT_ROOT': directory, 'MCE_CONFIG_FILE': './configs/mce.yaml'})
            config = next(o['data'] for o in values['platformObjects'] if o['kind'] == 'ConfigMap')
            self.assertEqual(config['mce_config.yaml'], 'engine:\n  max_workers: 2\n')
            mce = next(o for o in values['platformObjects'] if o['kind'] == 'Deployment' and o['metadata']['name'] == 'mce')
            original = next(o for o in self.objects() if o['kind'] == 'Deployment' and o['metadata']['name'] == 'mce')
            self.assertNotEqual(mce['spec']['template']['metadata']['annotations'], original['spec']['template']['metadata']['annotations'])
            absolute = platform.values(env={'MCE_CONFIG_FILE': str(root / 'configs/mce.yaml')})
            self.assertEqual(next(o['data'] for o in absolute['platformObjects'] if o['kind'] == 'ConfigMap')['mce_config.yaml'], config['mce_config.yaml'])
            with self.assertRaisesRegex(FileNotFoundError, 'MCE_CONFIG_FILE'):
                platform.values(env={'DEMO_CFN_DEPLOYMENT_ROOT': directory, 'MCE_CONFIG_FILE': './missing.yaml'})

    def test_analysis_container_paths_and_queue_overrides_match_compose(self):
        settings = {'ANOMALY_CONFIG_FILE': '/image-config/anomaly.yaml',
                    'CONSISTENCY_CONFIG_FILE': '/image-config/consistency.yaml',
                    'NORMAL_BEHAVIOUR_CONFIG_FILE': '/image-config/normal.yaml',
                    'ANALYSIS_INPUT_QUEUE': 'custom-analysis', 'MCE_INPUT_QUEUE': 'custom-mce',
                    'MCE_OUTPUT_QUEUE': 'custom-output', 'GROUPING_INPUT_QUEUE': 'custom-grouping'}
        deployments = {o['metadata']['name']: o for o in platform.values(env=settings)['platformObjects'] if o['kind'] == 'Deployment'}
        for name, keys in {'analysis': ('ANOMALY_CONFIG_FILE', 'CONSISTENCY_CONFIG_FILE', 'NORMAL_BEHAVIOUR_CONFIG_FILE', 'ANALYSIS_INPUT_QUEUE'),
                           'mce': ('MCE_INPUT_QUEUE', 'MCE_OUTPUT_QUEUE'), 'grouping': ('GROUPING_INPUT_QUEUE',)}.items():
            container = deployments[name]['spec']['template']['spec']['containers'][0]
            env = {e['name']: e.get('value') for e in container['env']}
            for key in keys:
                self.assertEqual(env[key], settings[key])
            self.assertFalse(any(m['mountPath'].startswith('/image-config') for m in container['volumeMounts']))

    def test_explicit_resource_limited_profile_omits_only_analysis_workers(self):
        default = self.objects()
        reduced = platform.values(env={'NOA_K8S_ANALYSIS_WORKERS': 'false'})['platformObjects']
        omitted = {(o['kind'], o['metadata']['name']) for o in default} - {(o['kind'], o['metadata']['name']) for o in reduced}
        self.assertEqual(omitted, {('Deployment', name) for name in platform.WORKERS})
        self.assertTrue(any(o['kind'] == 'Job' for o in reduced))
        self.assertTrue(any(o['metadata']['name'] == 'rabbitmq' for o in reduced))
        reduced_broker = next(o for o in reduced if o['kind'] == 'Deployment' and o['metadata']['name'] == 'rabbitmq')
        self.assertNotIn('lifecycle', reduced_broker['spec']['template']['spec']['containers'][0])
        binding = next(o for o in reduced if o['kind'] == 'Job' and o['metadata']['name'].startswith('oxp-rabbitmq-init-'))
        self.assertTrue(binding['spec']['suspend'])
        self.assertFalse(any(o['spec'].get('suspend') for o in default if o['kind'] == 'Job'))
        cluster = Mock()
        cluster.kubectl.return_value = json.dumps({"status": {"conditions": [{"type": "Complete", "status": "True"}]}})
        platform.initialize(cluster, env={'NOA_K8S_ANALYSIS_WORKERS': 'false'})
        self.assertEqual(cluster.kubectl.call_count, 1)
        self.assertTrue(any(arg.startswith('oxp-clickhouse-init-') for arg in cluster.kubectl.call_args.args))
        with self.assertRaises(ValueError):
            platform.values(env={'NOA_K8S_ANALYSIS_WORKERS': 'maybe'})

    def test_management_browser_urls_follow_forwarded_ports(self):
        objects = platform.values(env={'MGMT_PORT': '19000', 'CF_UI_PORT': '19001'})['platformObjects']
        deployment = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'ioc-scale-cf-mgmt-plane-ui')
        env = {e['name']: e.get('value') for e in deployment['spec']['template']['spec']['containers'][0]['env']}
        self.assertEqual(env['NEXT_PUBLIC_CFN_UI_API_BASE_URL'], 'http://127.0.0.1:19000')
        self.assertEqual(env['NEXTAUTH_URL'], 'http://127.0.0.1:19001')

    def test_schema_bridge_and_clickhouse_auth_are_present(self):
        values = platform.values(env={})
        config = next(o['data'] for o in values['platformObjects'] if o['kind'] == 'ConfigMap')
        self.assertIn("rabbitmq_exchange_name = 'claris'", config['init-oxp-clickhouse.sql'])
        self.assertIn("WHERE SpanName = 'session.end'", config['init-oxp-clickhouse.sql'])
        self.assertIn('destination=new_session_in', config['init-oxp-rabbitmq.sh'])
        c = values['workloads']['clickhouse-server']['podSpec']['containers'][0]
        self.assertTrue(any(e['name'] == 'RABBITMQ_PASSWORD' for e in c['env']))
        self.assertTrue(any(m['subPath'] == 'clickhouse-rabbitmq-config.xml' for m in c['volumeMounts'] if 'subPath' in m))

    def test_jobs_are_bounded_and_content_addressed(self):
        jobs = [o for o in self.objects() if o['kind'] == 'Job']
        self.assertEqual(len(jobs), 2)
        for job in jobs:
            self.assertEqual(job['spec']['backoffLimit'], 2)
            self.assertEqual(job['spec']['activeDeadlineSeconds'], 900)
            self.assertRegex(job['metadata']['name'], r'oxp-(clickhouse|rabbitmq)-init-[a-f0-9]{10}$')
        changed = platform.values({'rabbitmq': 'rabbitmq:other'}, env={})['platformObjects']
        self.assertNotEqual([j['metadata']['name'] for j in jobs], [j['metadata']['name'] for j in changed if j['kind'] == 'Job'])

    def test_helm_accepts_platform_additions(self):
        result = subprocess.run(['helm', 'template', 'noa-demo', str(DEMO / 'helm'), '--namespace', 'ioc-noa-demo', '--values', '-'], input=json.dumps(platform.values(env={})), capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        docs = [json.loads(part[part.index('{'):]) for part in result.stdout.split('\n---') if '{' in part]
        self.assertTrue(any(o['kind'] == 'Deployment' and o['metadata']['name'] == 'norm' for o in docs))
        self.assertTrue(any(o['kind'] == 'Job' for o in docs))

    def test_failed_initializer_is_reported_without_waiting_full_deadline(self):
        cluster = Mock()
        cluster.kubectl.return_value = json.dumps({'status': {'conditions': [{'type': 'Failed', 'status': 'True'}]}})
        with self.assertRaisesRegex(RuntimeError, 'initialization job failed'):
            platform.initialize(cluster, env={'NOA_K8S_ANALYSIS_WORKERS': 'false'})

    def test_initializer_entrypoints_exist_in_the_mounted_configmap(self):
        objects = self.objects()
        files = next(o['data'] for o in objects if o['kind'] == 'ConfigMap')
        for job in (o for o in objects if o['kind'] == 'Job'):
            command = job['spec']['template']['spec']['containers'][0]['command']
            self.assertIn(Path(command[1]).name, files)


if __name__ == '__main__':
    unittest.main()
