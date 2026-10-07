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

    def test_single_slim_route_and_pinned_controller(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / 'base.yaml'
            base.write_text('services:\n' + ''.join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ('oxp-api', 'otel-collector', 'noa-trip-planner', 'ioc-scale-cfn-svc', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cf-cognition-engine', 'ioc-scale-cf-demo-ce')))
            for demo, source, destination in (
                ('agentbridge-sre', 'demo-triage-api', 'demo-remediation'),
                ('financial-assistant', 'financial-a2a-adapter', 'financial-gateway-relay'),
                ('noa-trip-planner', 'demo-noa-caller', 'demo-noa-adapter'),
            ):
                with self.subTest(demo=demo):
                    env = dict(os.environ, DEMO_PLATFORM='linux/arm64', DEMO_PROXY_ROOT=str(ROOT),
                               DEMO_ROOT=str(ROOT / 'demos' / 'docker-compose' / demo), COMPOSE_PROFILES='',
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
                    self.assertEqual(set(services[destination]['networks']),
                                     {'default', 'demo-slim'} if demo == 'noa-trip-planner' else {'demo-slim'})
                    self.assertEqual(set(services['demo-slim']['networks']), {'demo-slim'})
                    self.assertTrue(model['networks']['demo-slim']['internal'])
                    self.assertEqual([name for name in services if name.startswith('demo-agentbridge')],
                                     ['demo-agentbridge'])
                    runtime = services['demo-agentbridge']
                    self.assertEqual(set(runtime['networks']), {'default', 'demo-slim'})
                    self.assertEqual(runtime['environment']['SLIM_URL'], 'http://demo-slim:46357')
                    self.assertEqual(runtime['environment']['AGENTBRIDGE_PROTOCOL'], 'a2a')
                    expected_cf_destination = {'agentbridge-sre': 'remediation-agent', 'financial-assistant': 'financial-advisor', 'noa-trip-planner': 'noa-planner'}[demo]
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
                    if demo == 'noa-trip-planner':
                        self.assertNotIn('DEMO_POLICY_URL', services[source]['environment'])
                        self.assertIsNone(services['demo-fake-ce'].get('command'))
                        self.assertFalse(services['noa-trip-planner'].get('ports'))
                        self.assertEqual(runtime['environment']['AUDIT_CAPTURE_MAX_BYTES'], '65536')
                    else:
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
                    if demo == 'financial-assistant':
                        self.assertIn('demo-credit-bureau-mcp', services)
                        mcp = services['demo-credit-bureau-mcp']
                        self.assertEqual(mcp['environment']['IOC_WORKLOAD_NAME'], 'credit-bureau-mcp')
                        self.assertEqual(mcp['volumes'][0]['target'], '/run/ioc')
                        gateway = services['demo-slim-observation-gateway']
                        self.assertTrue(any(
                            volume.get('target') == '/run/ioc/credit-bureau-mcp'
                            for volume in gateway['volumes']
                        ))


if __name__ == '__main__':
    unittest.main()
