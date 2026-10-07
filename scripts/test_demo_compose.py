"""Render demo overlays without external checkouts or real credentials."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class DemoComposeTest(unittest.TestCase):
    def test_execution_mode_layout(self):
        self.assertTrue((ROOT / 'demos' / 'docker-compose' / 'README.md').is_file())
        self.assertTrue((ROOT / 'demos' / 'k8s' / 'README.md').is_file())
        self.assertTrue((ROOT / 'demos' / 'shared' / 'README.md').is_file())
        self.assertFalse((ROOT / 'demos' / 'shadi' / 'README.md').exists())

    def test_envoy_sre_noa_select_only_http_path_and_keep_names(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / 'base.yaml'
            base.write_text('services:\n' + ''.join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ('oxp-api', 'otel-collector', 'noa-trip-planner', 'ioc-scale-cfn-svc', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cf-cognition-engine', 'ioc-scale-cf-demo-ce')))
            for demo, source, destination in [('agentbridge-sre', 'demo-triage-api', 'demo-remediation'),
                                               ('noa-trip-planner', 'demo-noa-caller', 'demo-noa-adapter')]:
                with self.subTest(demo=demo):
                    root = ROOT / 'demos/docker-compose' / demo
                    env = os.environ | dict(DEMO_PLATFORM='linux/arm64', DEMO_PROXY_ROOT=str(ROOT),
                        DEMO_ROOT=str(root), DEMO_CREDENTIALS=directory, DEMO_AUDIT_DB_PASSWORD='fixture',
                        GITHUB_TOKEN='fixture', COMPOSE_PROFILES='')
                    result = subprocess.run(['docker', 'compose', '-f', str(base), '-f', str(root / 'compose.yaml'),
                        '-f', str(ROOT / 'demos/shared/compose.envoy.yaml'), '-f', str(root / 'compose.envoy.yaml'),
                        'config', '--format', 'json'], env=env, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    services = json.loads(result.stdout)['services']
                    self.assertNotIn('demo-agentbridge', services)
                    self.assertEqual(services[source]['image'], 'ioc-demo-http-host:dev')
                    self.assertEqual(services[destination]['image'], 'ioc-demo-http-host:dev')
                    self.assertEqual(services[source]['environment']['ADAPTER'], 'envoy')
                    self.assertEqual(services[source]['container_name'], 'ioc-scale-' + source)
                    self.assertEqual(services[destination]['container_name'], 'ioc-scale-' + destination)
                    self.assertEqual(services['demo-envoy']['container_name'], 'ioc-scale-demo-envoy')
                    self.assertNotIn('default', services[source]['networks'])
                    self.assertNotIn('demo-envoy-ingress', services[destination]['networks'])
                    self.assertNotIn('demo-agentbridge', services[source]['depends_on'])

    def test_noa_a2a_demos_have_explicit_container_names(self):
        with tempfile.TemporaryDirectory() as directory:
            cf_env = Path(directory) / 'cf.env'
            cf_env.write_text('', encoding='utf-8')
            for demo in ('noa-a2a',):
                with self.subTest(demo=demo):
                    result = subprocess.run(['docker', 'compose', '-f',
                        str(ROOT / 'demos/docker-compose' / demo / 'compose.yaml'), 'config',
                        '--format', 'json'],
                        env=os.environ | {'NOA_A2A_SAMPLE_ROOT': directory, 'DEMO_CREDENTIALS': directory,
                                          'DEMO_CF_ENV_FILE': str(cf_env)}, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    for name, service in json.loads(result.stdout)['services'].items():
                        self.assertTrue(service.get('container_name', '').startswith('ioc-scale-demo-'), name)

    def test_hosted_routes_and_pinned_controller(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / 'base.yaml'
            base.write_text('services:\n' + ''.join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ('oxp-api', 'otel-collector', 'noa-trip-planner', 'ioc-scale-cfn-svc', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cf-cognition-engine', 'ioc-scale-cf-demo-ce')))
            for demo, source, destination in (
                ('agentbridge-sre', 'demo-triage-api', 'demo-remediation'),
                ('noa-trip-planner', 'demo-noa-caller', 'demo-noa-adapter'),
            ):
                with self.subTest(demo=demo):
                    env = dict(os.environ, DEMO_PLATFORM='linux/arm64', DEMO_PROXY_ROOT=str(ROOT),
                               DEMO_ROOT=str(ROOT / 'demos' / 'docker-compose' / demo), COMPOSE_PROFILES='',
                               DEMO_CREDENTIALS=directory,
                               DEMO_AUDIT_DB_PASSWORD='fixture-only', DEMO_SLIM_SHARED_SECRET='s' * 32,
                               DEMO_SLIM_DESTINATION_SECRET='d' * 32, GITHUB_TOKEN='fixture-only',
                               LLM_API_BASE='http://fixture', LLM_API_KEY='fixture-only', LLM_MODEL_ID='fixture')
                    result = subprocess.run(['docker', 'compose', '-f', str(base), '-f',
                                             str(ROOT / 'demos' / 'docker-compose' / demo / 'compose.yaml'),
                                             'config', '--format', 'json'], env=env, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    model = json.loads(result.stdout)
                    services = model['services']
                    for service in services.values():
                        build = service.get('build', {})
                        dockerfile = build.get('dockerfile')
                        if dockerfile and dockerfile.startswith('demos/'):
                            self.assertTrue((ROOT / dockerfile).is_file(), dockerfile)
                    self.assertNotIn('ioc-scale-cf-cognition-engine', services)
                    self.assertNotIn('ioc-scale-cf-demo-ce', services)
                    self.assertEqual(services['ioc-scale-cfn-svc']['image'], 'ioc-scale-cfn-svc:demo')
                    self.assertEqual(services['ioc-scale-cfn-svc']['pull_policy'], 'never')
                    self.assertEqual(services['ioc-scale-cfn-svc']['platform'], 'linux/arm64')
                    self.assertEqual(set(services['demo-bootstrap']['environment']), {'MGMT_URL', 'CFN_NAME'})
                    self.assertEqual(set(services[source]['networks']), {'default', 'demo-slim'})
                    self.assertEqual(services[source]['environment']['OXP_API_URL'], 'http://oxp-api:8000')
                    self.assertEqual(services[source]['environment']['OXP_OTLP_URL'], 'http://otel-collector:4318')
                    self.assertEqual(services['oxp-api']['environment']['CLICKHOUSE_DATABASE'], 'default')
                    self.assertEqual(services['oxp-api']['environment']['CACHE_ENABLED'], 'false')
                    self.assertEqual(services[destination]['image'], 'ioc-demo-shadi-host:dev')
                    self.assertEqual(services[source]['image'], 'ioc-demo-shadi-host:dev')
                    self.assertEqual(services[destination]['command'][0], 'python')
                    self.assertNotIn('demo-slim', services)
                    self.assertTrue(model['networks']['demo-slim']['internal'])
                    self.assertEqual([name for name in services if name.startswith('demo-agentbridge')],
                                     ['demo-agentbridge'])
                    runtime = services['demo-agentbridge']
                    self.assertEqual(set(runtime['networks']), {'default', 'demo-slim'})
                    self.assertEqual(runtime['image'], 'ioc-shadi-hooks:dev')
                    self.assertEqual(runtime['container_name'], 'ioc-scale-demo-agentbridge')
                    self.assertEqual(runtime['environment']['SHADI_HOOK_CONFIG'], '/credentials/hooks.json')
                    self.assertNotIn('SLIM_URL', runtime['environment'])
                    self.assertEqual(services[source]['environment']['SHADI_MEDIATION_URL'], 'https://shadi-hooks:8443/evaluate')
                    explorer_ui = services['enforcement-explorer-ui']
                    self.assertEqual(explorer_ui['image'], 'ioc-enforcement-proxy-ui:dev')
                    self.assertEqual(
                        explorer_ui['environment']['PUBLIC_API_BASE_URL'],
                        'http://127.0.0.1:18082',
                    )
                    self.assertEqual(explorer_ui['ports'][0]['published'], '18091')
                    self.assertEqual(explorer_ui['ports'][0]['target'], 80)
                    self.assertEqual(
                        explorer_ui['build']['dockerfile'],
                        '../deployments/docker/Dockerfile.enforcement-proxy-frontend',
                    )
                    self.assertEqual(
                        explorer_ui['depends_on']['controller']['condition'],
                        'service_started',
                    )
                    if demo == 'noa-trip-planner':
                        self.assertNotIn('DEMO_POLICY_URL', services[source]['environment'])
                        self.assertIsNone(services['demo-fake-ce'].get('command'))
                        self.assertFalse(services['noa-trip-planner'].get('ports'))
                        self.assertGreaterEqual(int(runtime['environment']['AUDIT_CAPTURE_MAX_BYTES']), 73728)
                    self.assertEqual([name for name in services[source].get('depends_on', {})
                                      if 'agentbridge' in name], ['demo-agentbridge'])
                    controller = services['controller']['build']
                    self.assertEqual(controller['dockerfile'], 'deployments/docker/Dockerfile.enforcement-proxy-runtime-controller')
                    self.assertNotIn('additional_contexts', controller)
                    self.assertTrue(controller['secrets'])
                    self.assertEqual(services['demo-bootstrap']['depends_on']['demo-fake-ce']['condition'], 'service_healthy')
                    fake_ce = services['demo-fake-ce']
                    self.assertIn('demo-slim', fake_ce['networks'])
                    self.assertEqual(fake_ce['environment']['ADVERTISED_GRPC_ADDRESS'], 'demo-fake-ce:18001')
                    self.assertEqual(fake_ce['environment']['GRPC_LISTEN_ADDRESS'], ':18001')
                    self.assertTrue(fake_ce['build']['secrets'])


    def test_financial_profiles_are_independent_and_share_only_backend(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / 'base.yaml'
            base.write_text('services:\n' + ''.join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ('oxp-api', 'otel-collector', 'ioc-scale-cfn-svc', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cf-cognition-engine', 'ioc-scale-cf-demo-ce')))
            models = {}
            for adapter in ('shadi', 'envoy'):
                env = dict(os.environ, COMPOSE_PROFILES='', ADAPTER=adapter, DEMO_PLATFORM='linux/arm64',
                    DEMO_ROOT=str(ROOT / 'demos/docker-compose/financial-assistant'), DEMO_CREDENTIALS=directory,
                    DEMO_WORKER_IMAGE='ioc-financial-' + ('shadi-host' if adapter == 'shadi' else 'http-agent') + ':dev',
                    CFN_NAME='fixture', DEMO_AUDIT_DB_PASSWORD='fixture', LLM_API_BASE='https://fixture',
                    LLM_API_KEY='fixture', LLM_MODEL_ID='fixture')
                result = subprocess.run(['docker', 'compose', '-f', str(base), '-f',
                    str(ROOT / 'demos/docker-compose/financial-assistant/compose.yaml'), '-f',
                    str(ROOT / f'demos/docker-compose/financial-assistant/compose.{adapter}.yaml'), 'config', '--format', 'json'],
                    env=env, text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                models[adapter] = json.loads(result.stdout)
                services = models[adapter]['services']
                for name, suffix in {'controller': 'controller', 'postgres': 'postgres',
                                     'demo-fake-ce': 'fake-ce', 'demo-bootstrap': 'bootstrap',
                                     'demo-config': 'config', 'demo-chat-ui': 'chat-ui',
                                     'enforcement-explorer-ui': 'enforcement-explorer-ui',
                                     'credit-bureau-mcp': 'credit-bureau-mcp',
                                     'financial-a2a-adapter': 'a2a-adapter', 'loan-advisor': 'loan-advisor',
                                     'credit-bureau-agent': 'credit-bureau-agent', 'fraud-agent': 'fraud-agent'}.items():
                    self.assertEqual(services[name].get('container_name'), f'ioc-scale-demo-financial-{suffix}')
                for name in ('controller', 'postgres', 'demo-fake-ce', 'demo-bootstrap', 'demo-config',
                             'demo-chat-ui', 'enforcement-explorer-ui', 'credit-bureau-mcp',
                             'financial-a2a-adapter', 'loan-advisor', 'credit-bureau-agent', 'fraud-agent'):
                    self.assertEqual(services[name].get('platform'), 'linux/arm64', name)
                for name in (('shadi-hooks',) if adapter == 'shadi' else ('sidecar-init', 'traceparent-init', 'envoy')):
                    self.assertEqual(services[name].get('platform'), 'linux/arm64', name)
                self.assertNotIn('ioc-scale-cf-demo-ce', services)
                self.assertNotIn('ioc-scale-cf-cognition-engine', services)
                self.assertEqual(services['demo-fake-ce']['environment']['OXP_API_URL'], 'http://oxp-api:8000')
                self.assertEqual(services['oxp-api']['environment']['CACHE_ENABLED'], 'false')
                self.assertNotIn('demo-slim', services)
                self.assertNotIn('demo-slim-observation-gateway', services)
                self.assertNotIn('aggregator', services)
                self.assertNotIn('demo-audit-ui', services)
                explorer = services['enforcement-explorer-ui']
                self.assertEqual(explorer['image'], 'ioc-enforcement-proxy-ui:dev')
                self.assertEqual(explorer['environment']['PUBLIC_API_BASE_URL'], 'http://127.0.0.1:18082')
                self.assertEqual(explorer['ports'][0]['published'], '18091')
                self.assertEqual('envoy' in services, adapter == 'envoy')
                self.assertEqual('shadi-hooks' in services, adapter == 'shadi')
                for service in services.values():
                    self.assertTrue(set(service.get('depends_on', {})).issubset(services))
                for name in ('loan-advisor', 'credit-bureau-agent', 'fraud-agent'):
                    service = services[name]
                    self.assertEqual(service['image'], env['DEMO_WORKER_IMAGE'])
                    own_mounts = [v for v in service['volumes'] if v['target'] == '/credentials']
                    self.assertEqual(len(own_mounts), 1)
                    self.assertTrue(own_mounts[0]['read_only'])
                    self.assertTrue(own_mounts[0]['source'].endswith('/' + name))
                self.assertNotIn('LLM_API_KEY', services['financial-a2a-adapter']['environment'])
                for name in ('financial-a2a-adapter', 'loan-advisor', 'credit-bureau-agent', 'fraud-agent'):
                    self.assertEqual(services[name]['environment']['OXP_API_URL'], 'http://oxp-api:8000')
                    self.assertEqual(services[name]['environment']['OXP_OTLP_URL'], 'http://otel-collector:4318')
                    self.assertIn('default', services[name]['networks'])
            for name in ('controller', 'postgres', 'demo-fake-ce', 'demo-chat-ui', 'enforcement-explorer-ui', 'credit-bureau-mcp'):
                self.assertEqual(models['shadi']['services'][name], models['envoy']['services'][name])


if __name__ == '__main__':
    unittest.main()
