"""Run the public Minikube entry point without Docker, a cluster or credentials."""
import json
import subprocess
import unittest
import os
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


class MinikubeDemoDispatchTest(unittest.TestCase):
    def setUp(self):
        image_keys = {'MEDIATION_CORE_IMAGE', 'FRONTEND_IMAGE', 'SIDECAR_IMAGE',
                      'TRACEPARENT_WASM_IMAGE', 'OPERATOR_IMAGE', 'SHADI_VERIFIER_IMAGE',
                      'SHADI_HOST_IMAGE', 'SLIM_MCP_HOST_IMAGE', 'MCP_GUARD_IMAGE'}
        self.env = {key: value for key, value in os.environ.items()
                    if key not in image_keys and not key.startswith(('DEMO_', 'NOA_K8S_', 'ENFORCEMENT_', 'CF_', 'OXP_'))}
        self.env.update(DEMO_ENV_FILE='/dev/null', NOA_K8S_LLM_ENV='/dev/null',
                        DEMO_CFN_DEPLOYMENT_ROOT=str(ROOT / 'tests/nonexistent-cf-fixture'))

    def test_pull_mode_reaches_the_rendered_shadi_and_native_mcp_images(self):
        result = subprocess.run(['make', '--silent', 'demo', 'name=noa', 'adapter=shadi',
                                 'infra=mini-kube', 'images=pull', 'action=config'],
                                cwd=ROOT, capture_output=True, text=True,
                                env=self.env | {'CF_REGISTRY': 'registry.example/team',
                                                  'ENFORCEMENT_SLIM_MCP_HOST_TAG': 'release-test'})
        self.assertEqual(result.returncode, 0, result.stderr)
        objects = json.loads(result.stdout)['items']
        images = next(o['data'] for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-images')
        self.assertEqual(images['slim-mcp-host'], 'registry.example/team/ioc-scaling-enforcement-proxy-slim-mcp-host:release-test')
        self.assertEqual(images['shadi-host'], 'registry.example/team/ioc-scaling-enforcement-proxy-shadi-host:latest')
        self.assertEqual(images['mediation-core'], 'registry.example/team/ioc-scaling-enforcement-mediation:latest')
        self.assertEqual(images['shadi-mas'], 'ioc-noa-mas-shadi:dev')
        destination = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'noa-mcp-host')
        self.assertEqual(destination['spec']['template']['spec']['containers'][0]['image'], images['slim-mcp-host'])

    def test_envoy_operator_uses_shared_published_tag(self):
        result = subprocess.run(['make', '--silent', 'demo', 'name=noa', 'adapter=envoy',
                                 'infra=mini-kube', 'images=pull', 'action=images'],
                                cwd=ROOT, capture_output=True, text=True,
                                env=self.env | {'CF_REGISTRY': 'registry.example/team',
                                                  'ENFORCEMENT_OPERATOR_TAG': 'operator-test'})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('registry.example/team/ioc-scaling-enforcement-proxy-operator:operator-test', result.stdout)

    def test_explicit_shell_reference_still_overrides_registry_and_tag(self):
        pinned = 'registry.example/custom-mcp@sha256:' + 'a' * 64
        result = subprocess.run(['make', '--silent', 'demo', 'name=noa', 'adapter=shadi',
                                 'infra=mini-kube', 'images=pull', 'action=images'], cwd=ROOT,
                                capture_output=True, text=True, env=self.env | {'SLIM_MCP_HOST_IMAGE': pinned})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('slim-mcp-host\t' + pinned, result.stdout)

    def test_render_uses_current_main_images_and_demo_ce_contract(self):
        for adapter in ('envoy', 'shadi'):
            with self.subTest(adapter=adapter):
                result = subprocess.run(['make', '--silent', 'demo', 'name=noa',
                                         'adapter=' + adapter, 'infra=mini-kube', 'action=config'],
                                        cwd=ROOT, capture_output=True, text=True, env=self.env)
                self.assertEqual(result.returncode, 0, result.stderr)
                objects = json.loads(result.stdout)['items']
                images = next(o['data'] for o in objects if o['kind'] == 'ConfigMap'
                              and o['metadata']['name'] == 'demo-images')
                self.assertEqual(images['noa'], 'ghcr.io/cisco-eti/oxp/container-images/noa-trip-planner-a2a:latest')
                self.assertEqual(images['demo-ce'], 'ghcr.io/cisco-eti/ioc-scale-cf-demo-ce/demo-ce:latest')
                self.assertEqual(images['event-exporter'], 'ghcr.io/cisco-eti/oxp/container-images/event-exporter:latest')
                ce = next(o for o in objects if o['kind'] == 'Deployment'
                          and o['metadata']['name'] == 'ioc-scale-cf-demo-ce')
                container = ce['spec']['template']['spec']['containers'][0]
                environment = {e['name']: e.get('value') for e in container['env']}
                names = set(environment)
                self.assertNotIn('CE_EVIDENCE', names)
                self.assertNotIn('CE_TOOL_PREFIX', names)
                self.assertNotIn('CE_POLICY_FILE', names)
                self.assertEqual(environment['CE_CONFIG_FILE'], '/etc/demo-ce/config.json')
                self.assertEqual(environment['ADVERTISED_GRPC_ADDRESS'], 'ioc-scale-cf-demo-ce:18001')
                configs = next(o['data'] for o in objects if o['kind'] == 'ConfigMap'
                               and o['metadata']['name'] == 'demo-configs')
                self.assertEqual(json.loads(configs['config.json']), json.loads(
                    (ROOT / 'demos/docker-compose/noa/config/config.json').read_text()))
                self.assertIn('http://ioc-scale-cf-demo-ce:18000/events', configs['event-rules.yaml'])

    def test_logging_options_reach_each_adapter_and_demo_ce(self):
        for adapter, deployment in (('envoy', 'envoy'), ('shadi', 'enforcement-shadi-verifier')):
            with self.subTest(adapter=adapter):
                result = subprocess.run(['make', '--silent', 'demo', 'name=noa',
                                         'adapter=' + adapter, 'infra=mini-kube', 'action=config'],
                                        cwd=ROOT, capture_output=True, text=True,
                                        env=self.env | {'LOG_FORMAT': 'json', 'LOG_LEVEL': 'debug',
                                                        'NO_COLOR': '1', 'DEMO_CE_LOG_FORMAT': 'console'})
                self.assertEqual(result.returncode, 0, result.stderr)
                objects = json.loads(result.stdout)['items']
                def environment(name):
                    workload = next(o for o in objects if o['kind'] == 'Deployment'
                                    and o['metadata']['name'] == name)
                    return {e['name']: e.get('value') for e in workload['spec']['template']['spec']['containers'][0]['env']}
                proxy, ce = environment(deployment), environment('ioc-scale-cf-demo-ce')
                self.assertEqual({k: proxy.get(k) for k in ('LOG_FORMAT', 'LOG_LEVEL', 'NO_COLOR')},
                                 {'LOG_FORMAT': 'json', 'LOG_LEVEL': 'debug', 'NO_COLOR': '1'})
                self.assertEqual({k: ce.get(k) for k in ('LOG_FORMAT', 'LOG_LEVEL', 'NO_COLOR')},
                                 {'LOG_FORMAT': 'console', 'LOG_LEVEL': 'debug', 'NO_COLOR': '1'})

    def test_both_adapters_render_minikube_manifests_without_environment(self):
        for adapter in ('envoy', 'shadi'):
            with self.subTest(adapter=adapter):
                result = subprocess.run(['make', '--silent', 'demo', 'name=noa',
                                         'adapter=' + adapter, 'infra=mini-kube', 'action=config'],
                                        cwd=ROOT, capture_output=True, text=True, env=self.env)
                self.assertEqual(result.returncode, 0, result.stderr)
                manifest = json.loads(result.stdout)
                self.assertEqual(manifest['kind'], 'List')
                self.assertTrue(any(o['kind'] == 'Deployment' and o['metadata']['name'] == 'noa'
                                    for o in manifest['items']))
                self.assertFalse(any(o['kind'] == 'Secret' for o in manifest['items']))

    def test_old_k8s_selector_is_rejected_instead_of_starting_a_demo(self):
        result = subprocess.run(['bash', 'scripts/demos/demo.sh', 'noa', 'config', 'envoy', 'k8s'],
                                cwd=ROOT, capture_output=True, text=True)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn('mini-kube', result.stderr)

    def test_renamed_launcher_help_resolves_the_minikube_configuration(self):
        result = subprocess.run(['bash', 'scripts/demos/run-noa-mini-kube.sh', '--help'],
                                cwd=ROOT, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('demos/mini-kube/noa/config/.env.sample', result.stdout)
