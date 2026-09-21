"""Render demo overlays without external checkouts or real credentials."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class DemoComposeTest(unittest.TestCase):
    def test_isolated_routes_and_pinned_controller(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory) / 'base.yaml'
            base.write_text('services:\n' + ''.join(
                f'  {name}:\n    image: fixture\n    healthcheck:\n      test: [CMD, "true"]\n'
                for name in ('ioc-scale-cfn-svc', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cf-cognition-engine')))
            for demo, source, destination in (
                ('agentbridge-sre', 'demo-triage-api', 'demo-remediation'),
                ('financial-assistant', 'financial-a2a-adapter', 'financial-gateway-relay'),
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
                    self.assertEqual(services['ioc-scale-cfn-svc']['image'], 'ioc-scale-cfn-svc:demo')
                    self.assertEqual(services['ioc-scale-cfn-svc']['pull_policy'], 'never')
                    self.assertEqual(services['ioc-scale-cfn-svc']['platform'], 'linux/arm64')
                    self.assertEqual(set(services[source]['networks']), {'demo-ingress'})
                    self.assertEqual(set(services[destination]['networks']), {'demo-egress'})
                    for bridge in ('demo-agentbridge', 'demo-agentbridge-restricted'):
                        runtime = services[bridge]
                        self.assertEqual(set(runtime['networks']), {'default', 'demo-ingress', 'demo-egress'})
                        self.assertNotIn('SLIM_URL', runtime['environment'])
                        self.assertEqual(runtime['environment']['AGENTBRIDGE_PROTOCOL'], 'a2a')
                        for leg in ('ingress', 'egress'):
                            self.assertEqual(runtime['environment'][f'SLIM_{leg.upper()}_URL'],
                                             f'http://demo-slim-{leg}:46357')
                            self.assertEqual(set(services[f'demo-slim-{leg}']['networks']), {f'demo-{leg}'})
                            self.assertTrue(model['networks'][f'demo-{leg}']['internal'])
                    controller = services['controller']['build']
                    self.assertEqual(controller['dockerfile'], 'deployments/docker/Dockerfile.enforcement-proxy-runtime-controller')
                    self.assertNotIn('additional_contexts', controller)
                    self.assertTrue(controller['secrets'])
                    self.assertEqual(services['demo-bootstrap']['depends_on']['demo-fake-ce']['condition'], 'service_healthy')
                    fake_ce = services['demo-fake-ce']
                    self.assertEqual(fake_ce['environment']['ADVERTISED_GRPC_ADDRESS'], 'demo-fake-ce:18001')
                    self.assertEqual(fake_ce['environment']['GRPC_LISTEN_ADDRESS'], ':18001')
                    self.assertTrue(fake_ce['build']['secrets'])


if __name__ == '__main__':
    unittest.main()
