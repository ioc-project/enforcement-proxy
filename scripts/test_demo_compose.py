"""Render demo overlays without external checkouts or real credentials."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class DemoComposeTest(unittest.TestCase):
    def test_single_slim_route_and_pinned_controller(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / 'base.yaml'
            base.write_text('services:\n' + ''.join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ('ioc-scale-cfn-svc', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cf-cognition-engine', 'ioc-scale-cf-demo-ce')))
            for demo, source, destination in (
                ('agentbridge-sre', 'demo-triage-api', 'demo-remediation'),
            ):
                with self.subTest(demo=demo):
                    env = dict(os.environ, DEMO_PLATFORM='linux/arm64', DEMO_PROXY_ROOT=str(ROOT),
                               DEMO_ROOT=str(ROOT / 'demos' / demo), COMPOSE_PROFILES='',
                               DEMO_AUDIT_DB_PASSWORD='fixture-only', DEMO_SLIM_SHARED_SECRET='s' * 32,
                               DEMO_SLIM_DESTINATION_SECRET='d' * 32, GITHUB_TOKEN='fixture-only',
                               LLM_API_BASE='http://fixture', LLM_API_KEY='fixture-only', LLM_MODEL_ID='fixture')
                    result = subprocess.run(['docker', 'compose', '-f', str(base), '-f',
                                             str(ROOT / 'demos' / demo / 'compose.yaml'),
                                             'config', '--format', 'json'], env=env, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    model = json.loads(result.stdout)
                    services = model['services']
                    self.assertNotIn('ioc-scale-cf-cognition-engine', services)
                    self.assertNotIn('ioc-scale-cf-demo-ce', services)
                    self.assertEqual(services['ioc-scale-cfn-svc']['image'], 'ioc-scale-cfn-svc:demo')
                    self.assertEqual(services['ioc-scale-cfn-svc']['pull_policy'], 'never')
                    self.assertEqual(services['ioc-scale-cfn-svc']['platform'], 'linux/arm64')
                    self.assertEqual(set(services['demo-bootstrap']['environment']), {'MGMT_URL', 'CFN_NAME'})
                    self.assertEqual(set(services[source]['networks']), {'demo-slim'})
                    self.assertEqual(set(services[destination]['networks']), {'demo-slim'})
                    self.assertEqual(set(services['demo-slim']['networks']), {'demo-slim'})
                    self.assertTrue(model['networks']['demo-slim']['internal'])
                    self.assertEqual([name for name in services if name.startswith('demo-agentbridge')],
                                     ['demo-agentbridge'])
                    runtime = services['demo-agentbridge']
                    self.assertEqual(set(runtime['networks']), {'default', 'demo-slim'})
                    self.assertEqual(runtime['environment']['SLIM_URL'], 'http://demo-slim:46357')
                    self.assertEqual(runtime['environment']['AGENTBRIDGE_PROTOCOL'], 'a2a')
                    expected_cf_destination = 'remediation-agent' if demo == 'agentbridge-sre' else 'financial-advisor'
                    self.assertEqual(runtime['environment']['CF_DESTINATION_AGENT_ID'], expected_cf_destination)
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
                    self.assertEqual(services[source]['environment']['DEMO_CE_FIXTURE_URL'], 'http://demo-fake-ce:18000')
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
                for name in ('ioc-scale-cfn-svc', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cf-demo-ce')))
            models = {}
            for adapter in ('shadi', 'envoy'):
                env = dict(os.environ, COMPOSE_PROFILES='', ADAPTER=adapter, DEMO_PLATFORM='linux/arm64',
                    DEMO_ROOT=str(ROOT / 'demos/financial-assistant'), DEMO_CREDENTIALS=directory,
                    DEMO_WORKER_IMAGE='ioc-financial-' + ('shadi-host' if adapter == 'shadi' else 'http-agent') + ':dev',
                    CFN_NAME='fixture', DEMO_AUDIT_DB_PASSWORD='fixture', LLM_API_BASE='https://fixture',
                    LLM_API_KEY='fixture', LLM_MODEL_ID='fixture')
                result = subprocess.run(['docker', 'compose', '-f', str(base), '-f',
                    str(ROOT / 'demos/financial-assistant/compose.yaml'), '-f',
                    str(ROOT / f'demos/financial-assistant/compose.{adapter}.yaml'), 'config', '--format', 'json'],
                    env=env, text=True, capture_output=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                models[adapter] = json.loads(result.stdout)
                services = models[adapter]['services']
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
            for name in ('controller', 'postgres', 'demo-fake-ce', 'demo-chat-ui', 'enforcement-explorer-ui', 'credit-bureau-mcp'):
                self.assertEqual(models['shadi']['services'][name], models['envoy']['services'][name])


if __name__ == '__main__':
    unittest.main()
