"""NOA Kubernetes configuration contracts; no cluster or Docker mutations."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
DEMO = ROOT / 'demos/mini-kube/noa'
SPECIALISTS = {'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'}


class NoaKubernetesTest(unittest.TestCase):
    def driver(self):
        self.assertTrue((DEMO / 'runtime/run.py').is_file(), 'NOA Kubernetes driver is missing')
        spec = importlib.util.spec_from_file_location('noa_minikube', DEMO / 'runtime/run.py')
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module

    def render(self, *extra):
        self.assertTrue((DEMO / 'helm/Chart.yaml').is_file(), 'NOA Kubernetes chart is missing')
        result = subprocess.run(['helm', 'template', 'noa-demo', str(DEMO / 'helm'), '--namespace', 'ioc-noa-demo', *extra], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        return [json.loads(part[part.index('{'):]) for part in result.stdout.split('\n---') if '{' in part]

    def test_noa_native_processes_and_policy_ce_replace_financial_stack(self):
        objects = self.render()
        deps = {o['metadata']['name']: o for o in objects if o['kind'] == 'Deployment'}
        self.assertTrue(SPECIALISTS | {'noa', 'noa-mcp', 'noa-ui', 'ioc-scale-cf-demo-ce', 'event-exporter', 'enforcement-mediation-core'} <= deps.keys())
        self.assertFalse(any(o['kind'] == 'Secret' for o in objects))
        self.assertNotIn('financial', json.dumps(objects).lower())
        for name in SPECIALISTS | {'noa', 'noa-mcp'}:
            container = deps[name]['spec']['template']['spec']['containers'][0]
            self.assertIn('noa-trip-planner-a2a:', container['image'])
            self.assertEqual(container['command'], ['/app/bin/mcp-server' if name == 'noa-mcp' else '/app/bin/main'])
        self.assertTrue(all(deps[r]['spec']['template']['metadata']['labels']['istio.io/rev'] == 'noa' for r in SPECIALISTS))
        self.assertEqual(deps['noa']['spec']['template']['metadata']['annotations']['sidecar.istio.io/inject'], 'false')
        ce = deps['ioc-scale-cf-demo-ce']['spec']['template']['spec']['containers'][0]
        self.assertIn('/demo-ce:', ce['image'])
        self.assertIn({'name': 'CE_MAS_FILE', 'value': '/demo-state/mas-id'}, ce['env'])
        configs = next(o['data'] for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-configs')
        self.assertEqual(json.loads(configs['config.json']), json.loads((ROOT / 'demos/docker-compose/noa/config/config.json').read_text()))
        self.assertIn('otlp/events', json.loads(configs['collector.json'])['service']['pipelines']['logs']['exporters'])

    def test_mas_adopts_three_specialists_and_retains_stores(self):
        objects = self.render('--set', 'mas.id=12ad4567-1234-4567-8901-123456789abc')
        mas = next(o for o in objects if o['kind'] == 'MultiAgentSystem')
        self.assertEqual({a['kubernetesWorkloadName'] for a in mas['spec']['apps']}, SPECIALISTS)
        claims = [o for o in objects if o['kind'] == 'PersistentVolumeClaim']
        self.assertEqual(len(claims), 4)
        self.assertTrue(all(o['metadata']['annotations']['helm.sh/resource-policy'] == 'keep' for o in claims))

    def test_ce_registration_resolves_to_its_health_endpoint(self):
        ce = next(o for o in self.render() if o['kind'] == 'Deployment' and o['metadata']['name'] == 'ioc-scale-cf-demo-ce')
        container = ce['spec']['template']['spec']['containers'][0]
        env = {e['name']: e.get('value') for e in container['env']}
        # CFN appends the CE's registered health_endpoint to health_url.
        probe_url = env['ADVERTISED_HEALTH_URL'].rstrip('/') + '/healthz'
        self.assertEqual(probe_url, 'http://ioc-scale-cf-demo-ce:18000/healthz')
        self.assertEqual(container['livenessProbe']['httpGet']['path'], '/healthz')

    def test_routes_preserve_native_observe_context_without_duplicate_owners(self):
        profiles = self.driver().profiles('mas-id')
        self.assertEqual(set(profiles), SPECIALISTS)
        for name, spec in profiles.items():
            self.assertEqual(spec['mediation']['outbound']['routes'], [])
            routes = spec['mediation']['inbound']['routes']
            self.assertEqual({r['path'] for r in routes}, {'/message:send', '/message:stream'})
            self.assertTrue(all(r['activity_context'] == 'a2a_observe' and r['activity_profile'] == 'external' and r['source_agent_id'] == 'noa-moderator' and r['destination_agent_id'] == name and r['upstream_cluster'] == 'inbound|8000||' for r in routes))

    def test_llm_settings_are_data_and_shell_overrides_file(self):
        demo = self.driver()
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / '.env'
            path.write_text("AI_GATEWAY_BASE_URL=https://file.example/v1\nAI_GATEWAY_API_KEY='$(do-not-execute)'\nNOA_LLM_MODEL=test-model\n")
            with patch.dict(os.environ, {'AI_GATEWAY_BASE_URL': 'https://shell.example/v1'}, clear=True):
                values = demo.credentials(path)
        self.assertEqual(values['llm-base'], 'https://shell.example/v1')
        self.assertEqual(values['llm-key'], '$(do-not-execute)')
        self.assertEqual(values['llm-model'], 'test-model')

    def test_template_dispatch_needs_no_env_docker_or_cluster(self):
        result = subprocess.run(['make', '--silent', 'demo', 'name=noa', 'adapter=envoy', 'infra=mini-kube', 'action=config'], cwd=ROOT, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        manifest = json.loads(result.stdout)
        self.assertEqual(manifest['kind'], 'List')
        self.assertTrue(any(o['kind'] == 'Deployment' and o['metadata']['name'] == 'noa' for o in manifest['items']))

    def test_image_overrides_and_boundary_disabled_reach_render(self):
        objects = self.render('--set-string', 'images.noa=example/noa@sha256:'+'a'*64, '--set', 'credentialsSecret=custom')
        noa = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'noa')
        container = noa['spec']['template']['spec']['containers'][0]
        self.assertEqual(container['image'], 'example/noa@sha256:'+'a'*64)
        self.assertTrue(all(e['valueFrom']['secretKeyRef']['name'] == 'custom' for e in container['env'] if 'valueFrom' in e))

    def test_verification_rejects_executed_blocks_and_uncorrelated_allows(self):
        self.assertTrue((DEMO / 'verification/verify.py').is_file(), 'Kubernetes NOA verification is missing')
        spec = importlib.util.spec_from_file_location('noa_minikube_verification', DEMO / 'verification/verify.py')
        verification = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(verification)
        records = [{'traceId': 'a'*32, 'spanId': str(i)*16, 'destinationAgentId': role,
                    'appliedOutcome': 'APPLIED_OUTCOME_ALLOWED', 'upstreamInvocation': 'UPSTREAM_INVOCATION_STATE_COMPLETED'}
                   for i, role in enumerate(sorted(SPECIALISTS), 1)]
        spans = [{'TraceId': r['traceId'], 'SpanId': r['spanId'], 'SpanName': r['destinationAgentId'].removeprefix('noa-').replace('-', '_')+'.agent', 'StatusCode': 'Ok'} for r in records]
        verification.assert_case('allow', records, spans, SPECIALISTS)
        with self.assertRaises(AssertionError):
            verification.assert_case('allow', records, spans[:-1], SPECIALISTS)
        blocked = [dict(records[0], appliedOutcome='APPLIED_OUTCOME_BLOCKED', upstreamInvocation='UPSTREAM_INVOCATION_STATE_NOT_CALLED')]
        verification.assert_case('block', blocked, [], SPECIALISTS)
        with self.assertRaises(AssertionError):
            verification.assert_case('block', blocked, spans[:1], SPECIALISTS)

    def test_helm_accepts_repository_tag_or_latest_and_exports_resolved_strings(self):
        for options, expected in [
            (['--set-string', 'images.noa.repository=example/noa', '--set-string', 'images.noa.tag=release-test'], 'example/noa:release-test'),
            (['--set-string', 'images.noa.repository=example/noa', '--set-string', 'images.noa.tag='], 'example/noa:latest')]:
            objects = self.render(*options)
            noa = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'noa')
            self.assertEqual(noa['spec']['template']['spec']['containers'][0]['image'], expected)
            images = next(o['data'] for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-images')
            self.assertEqual(images['noa'], expected)
            self.assertTrue(all(isinstance(v,str) for v in images.values()))

    def test_existing_minikube_profile_gets_required_resources_without_recreation(self):
        from types import SimpleNamespace
        demo = self.driver()
        calls = []
        def command(*args, **kwargs):
            calls.append(args)
            if args[:2] == ('docker', 'inspect'):
                return '{"memory":6442450944,"cpus":4000000000}'
            return ''
        with patch.object(demo, 'command', command), patch.object(demo.helm_deploy, 'install_istio'):
            demo.cluster_up(SimpleNamespace(context='ioc-istio-qualification'))
        self.assertTrue(any(c[:2] == ('docker', 'update') and '--memory' in c and '--cpus' in c for c in calls))
        self.assertFalse(any('delete' in c for c in calls))

    def test_healthy_minikube_profile_is_reused_and_incomplete_profiles_start(self):
        from types import SimpleNamespace
        demo = self.driver()
        healthy = {'Host': 'Running', 'Kubelet': 'Running', 'APIServer': 'Running', 'Kubeconfig': 'Configured'}
        for status, should_start in ((json.dumps(healthy), False),
                                     (json.dumps(dict(healthy, APIServer='Stopped')), True),
                                     (json.dumps({'Host': 'Stopped'}), True), ('', True)):
            with self.subTest(status=status):
                calls = []
                def command(*args, **kwargs):
                    calls.append(args)
                    if args[:2] == ('minikube', 'status'):
                        return status
                    if args[:2] == ('docker', 'inspect'):
                        return '{"memory":8589934592,"cpus":6000000000}'
                    return ''
                with patch.object(demo, 'command', command), patch.object(demo.helm_deploy, 'install_istio'):
                    demo.cluster_up(SimpleNamespace(context='ioc-istio-qualification'))
                self.assertEqual(sum(c[:2] == ('minikube', 'start') for c in calls), int(should_start))


if __name__ == '__main__':
    unittest.main()
