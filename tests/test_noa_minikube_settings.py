"""Cross-infrastructure configuration semantics, without Docker or cluster access."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('noa_settings', ROOT / 'demos/mini-kube/noa/runtime/settings.py')
settings = importlib.util.module_from_spec(spec)
spec.loader.exec_module(settings)


class NoaSettingsTest(unittest.TestCase):
    def rendered_backend_mode(self, adapter, mode=None):
        env = {'PATH': os.environ['PATH'], 'DEMO_ADAPTER': adapter,
               'DEMO_CFN_DEPLOYMENT_ROOT': '/absent/cf',
               'DEMO_ENV_FILE': '/absent/demo.env', 'NOA_K8S_LLM_ENV': '/absent/k8s.env'}
        if mode is not None:
            env['AUDIT_PERSISTENCE_MODE'] = mode
        result = subprocess.run([sys.executable, str(ROOT / 'demos/mini-kube/noa/runtime/run.py'),
                                 'template'], env=env, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        deployments = [o for o in json.loads(result.stdout)['items'] if o['kind'] == 'Deployment']
        for deployment in deployments:
            for container in deployment['spec']['template']['spec']['containers']:
                entries = {row['name']: row.get('value') for row in container.get('env', [])}
                if deployment['metadata']['name'] == 'enforcement-mediation-core':
                    selected = entries.get('AUDIT_PERSISTENCE_MODE')
                else:
                    self.assertNotIn('AUDIT_PERSISTENCE_MODE', entries, deployment['metadata']['name'])
        return selected

    def test_all_audit_boot_modes_reach_the_backend_for_both_adapters(self):
        for adapter in ('envoy', 'shadi'):
            for suffix in ('INTERNAL', 'NONE', 'CFN', 'INTERNAL_AND_CFN'):
                with self.subTest(adapter=adapter, mode=suffix):
                    mode = 'AUDIT_PERSISTENCE_MODE_' + suffix
                    self.assertEqual(self.rendered_backend_mode(adapter, mode), mode)

    def test_audit_boot_mode_defaults_to_internal_when_absent_or_empty(self):
        for adapter in ('envoy', 'shadi'):
            for mode in (None, ''):
                with self.subTest(adapter=adapter, mode=mode):
                    self.assertEqual(self.rendered_backend_mode(adapter, mode),
                                     'AUDIT_PERSISTENCE_MODE_INTERNAL')

    def test_explicit_environment_does_not_inherit_process_image_overrides(self):
        with patch.dict(settings.os.environ, {'SHADI_VERIFIER_IMAGE': 'registry.invalid/ambient:latest'}):
            mode, refs = settings.enforcement_selection({'DEMO_IMAGES': 'pull', 'CF_REGISTRY': 'registry.example/team'})
        self.assertEqual(mode, 'pull')
        self.assertEqual(refs['shadi-verifier'], 'registry.example/team/ioc-scaling-enforcement-proxy-shadi-verifier:latest')

    def test_shared_resolver_keeps_cf_pins_out_of_local_tags_and_reads_demo_mode(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root / '.env').write_text('ENFORCEMENT_SHADI_TAG=cf-release\nCF_REGISTRY=registry.example/team\n')
            demo = root / 'demo.env'
            demo.write_text('DEMO_IMAGES="pull" # published enforcement\nENFORCEMENT_SLIM_MCP_HOST_TAG=demo-release\n')
            env = settings.environment(root / 'missing.env', {'DEMO_CFN_DEPLOYMENT_ROOT': str(root),
                                       'DEMO_ENV_FILE': str(demo), 'DEMO_IMAGES': ''})
            refs = settings.images({}, env)
            self.assertEqual(refs['shadi-verifier'], 'registry.example/team/ioc-scaling-enforcement-proxy-shadi-verifier:cf-release')
            self.assertEqual(refs['slim-mcp-host'], 'registry.example/team/ioc-scaling-enforcement-proxy-slim-mcp-host:demo-release')
            env = settings.environment(root / 'missing.env', {'DEMO_CFN_DEPLOYMENT_ROOT': str(root),
                                       'DEMO_ENV_FILE': str(demo), 'DEMO_IMAGES': 'local'})
            self.assertEqual(settings.images({}, env)['shadi-verifier'], 'ioc-enforcement-shadi-verifier:dev')

    def test_cf_demo_kubernetes_and_shell_precedence_is_data_only(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / '.env').write_text('AI_GATEWAY_BASE_URL=https://cf/v1\nAI_GATEWAY_API_KEY=cf\n')
            demo = root / 'demo.env'
            demo.write_text("AI_GATEWAY_API_KEY='$(never-execute)'\nDEMO_MAS_IMAGE=repo/mas:latest\n")
            k8s = root / 'k8s.env'
            k8s.write_text('NOA_LLM_MODEL=demo-model\nCE_CONTEXT_WAIT=1s\n')
            env = settings.environment(k8s, {'DEMO_CFN_DEPLOYMENT_ROOT': str(root), 'DEMO_ENV_FILE': str(demo), 'NOA_LLM_MODEL': 'shell-model'})
            self.assertEqual(env['AI_GATEWAY_API_KEY'], '$(never-execute)')
            self.assertEqual(env['AI_GATEWAY_BASE_URL'], 'https://cf/v1')
            self.assertEqual(env['NOA_LLM_MODEL'], 'shell-model')
            self.assertEqual(env['CE_CONTEXT_WAIT'], '1s')
            self.assertEqual(settings.images({}, env)['noa'], 'repo/mas:latest')

    def test_shared_pins_and_explicit_kubernetes_image_precedence(self):
        base = json.loads((ROOT / 'demos/mini-kube/noa/helm/values.yaml').read_text())['images']
        refs = settings.images(base, {'CF_DEMO_CE_TAG': 'latest', 'NOA_K8S_IMAGE_NOA': 'repo/mas@sha256:' + 'a' * 64})
        self.assertTrue(refs['demo-ce'].endswith(':latest'))
        self.assertEqual(refs['noa'], 'repo/mas@sha256:' + 'a' * 64)
        self.assertEqual(settings.images(base, {})['noa'], settings.DEFAULTS['mas_image'])
        self.assertEqual(settings.runtime({}, 'shadi')['AUDIT_CAPTURE_MAX_BYTES'], '4096')
        self.assertEqual(settings.runtime({'CF_ENFORCEMENT_TIMEOUT': '3s'})['CF_ENFORCEMENT_TIMEOUT'], '3s')

    def test_compose_expressions_expand_defaults_and_preserve_runtime_secrets(self):
        values = settings.expand({'tag': '${CF_DEMO_CE_TAG:-latest}', 'nested': '${OXP_API_IMAGE:-${OXP_REGISTRY:-ghcr.io/oxp}/api:latest}', 'collector': '${env:CLICKHOUSE_PASSWORD}'}, {'CF_DEMO_CE_TAG': 'custom', 'OXP_REGISTRY': 'registry.example/oxp'})
        self.assertEqual(values['tag'], 'custom')
        self.assertEqual(values['nested'], 'registry.example/oxp/api:latest')
        self.assertEqual(values['collector'], '${env:CLICKHOUSE_PASSWORD}')
        with self.assertRaisesRegex(ValueError, 'Kubernetes Secret'):
            settings.expand('${AI_GATEWAY_API_KEY}', {'AI_GATEWAY_API_KEY': 'secret'})
        with self.assertRaisesRegex(ValueError, 'Required public'):
            settings.expand('${REQUIRED:?configure it}', {})

    def test_cf_event_exporter_selectors_and_full_image_precedence(self):
        base = json.loads((ROOT / 'demos/mini-kube/noa/helm/values.yaml').read_text())['images']
        env = {'OXP_REGISTRY': 'registry.example/oxp', 'NOA_EVENT_EXPORTER_TAG': 'latest'}
        self.assertEqual(settings.images(base, env)['event-exporter'], 'registry.example/oxp/event-exporter:latest')
        env['DEMO_EVENT_EXPORTER_IMAGE'] = 'private.example/exporter@sha256:' + 'a' * 64
        self.assertEqual(settings.images(base, env)['event-exporter'], env['DEMO_EVENT_EXPORTER_IMAGE'])
        env['NOA_K8S_IMAGE_EVENT_EXPORTER'] = 'local/exporter:dev'
        self.assertEqual(settings.images(base, env)['event-exporter'], 'local/exporter:dev')

    def test_native_helm_override_keeps_standard_image_tag_shape(self):
        import subprocess
        result = subprocess.run(['helm', 'template', 'noa-demo', str(ROOT / 'demos/mini-kube/noa/helm'), '--namespace', 'ioc-noa-demo', '--set-string', 'images.demo-ce.tag=custom-tag', '--set-string', 'environment.CE_CONTEXT_WAIT=2s'], text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        objects = [json.loads(part[part.index('{'):]) for part in result.stdout.split('\n---') if '{' in part]
        ce = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'ioc-scale-cf-demo-ce')['spec']['template']['spec']['containers'][0]
        self.assertTrue(ce['image'].endswith(':custom-tag'))
        self.assertIn({'name': 'CE_CONTEXT_WAIT', 'value': '2s'}, ce['env'])
