"""NOA configuration, assembled manifests and shared environment contracts."""
import importlib.util
import json
import yaml
import os
from pathlib import Path
import subprocess
import tempfile
import tarfile
import unittest
from unittest.mock import patch
import sys
from unittest.mock import Mock


ROOT = Path(__file__).resolve().parents[3]
DEMO = ROOT / 'demos/mini-kube/noa'
SPECIALISTS = {'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'}
spec = importlib.util.spec_from_file_location('noa_settings', ROOT / 'demos/mini-kube/noa/runtime/settings.py')
settings = importlib.util.module_from_spec(spec)
spec.loader.exec_module(settings)
spec = importlib.util.spec_from_file_location('cf_platform', DEMO / 'runtime/cf_platform.py')
platform = importlib.util.module_from_spec(spec)
spec.loader.exec_module(platform)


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
        return [o for o in yaml.safe_load_all(result.stdout) if o]

    def test_mas_adopts_three_specialists_and_retains_stores(self):
        objects = self.render('--set', 'mas.id=12ad4567-1234-4567-8901-123456789abc')
        mas = next(o for o in objects if o['kind'] == 'MultiAgentSystem')
        self.assertEqual({a['kubernetesWorkloadName'] for a in mas['spec']['apps']}, SPECIALISTS)
        claims = [o for o in objects if o['kind'] == 'PersistentVolumeClaim']
        self.assertEqual(len(claims), 4)
        self.assertTrue(all(o['metadata']['annotations']['helm.sh/resource-policy'] == 'keep' for o in claims))

    def test_mediation_probes_keep_database_free_settings_available_in_every_audit_mode(self):
        for mode in ('AUDIT_PERSISTENCE_MODE_NONE', 'AUDIT_PERSISTENCE_MODE_INTERNAL',
                     'AUDIT_PERSISTENCE_MODE_CFN', 'AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN'):
            objects = self.render('--set-string', 'environment.AUDIT_PERSISTENCE_MODE=' + mode)
            core = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'enforcement-mediation-core')
            app = core['spec']['template']['spec']['containers'][0]
            for probe in ('livenessProbe', 'startupProbe', 'readinessProbe'):
                self.assertEqual(app[probe]['httpGet'], {'path': '/v1/settings', 'port': 8082})
            self.assertIn({'name': 'AUDIT_PERSISTENCE_MODE', 'value': mode}, app['env'])

    def test_secure_journal_projects_only_referenced_server_and_gateway_credentials(self):
        driver = self.driver()
        import chart_values
        values = chart_values.values(env={'DEMO_ADAPTER': 'envoy', 'NOA_K8S_JOURNAL_TLS': 'true'})
        objects = driver.helm_deploy.render(driver.command, resolved=values)[1]
        core = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'enforcement-mediation-core')
        pod = core['spec']['template']['spec']
        app = pod['containers'][0]
        env = {e['name']: e.get('value') for e in app['env']}
        self.assertEqual(env['BFF_GRPC_ALLOW_INSECURE_LOCAL'], 'false')
        self.assertEqual(env['BFF_GRPC_TLS_CERT_FILE'], '/journal/tls.crt')
        self.assertIn('spiffe://noa.local/journal/envoy', env['BFF_GRPC_AUDIT_WRITER_IDENTITIES'])
        self.assertEqual(pod['securityContext']['fsGroup'], 65532)
        self.assertEqual(pod['volumes'], [{'name': 'journal', 'secret': {'secretName': 'noa-journal-server', 'defaultMode': 288}}])
        self.assertIn({'name': 'journal', 'mountPath': '/journal', 'readOnly': True}, app['volumeMounts'])
        gateway = values['workloads']['envoy']['podSpec']
        gateway_env = {e['name']: e.get('value') for e in gateway['containers'][0]['env']}
        self.assertEqual(gateway_env['AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL'], 'false')
        self.assertEqual(gateway_env['AUDIT_JOURNAL_TLS_CERT_FILE'], '/journal/tls.crt')
        self.assertEqual(gateway['securityContext']['fsGroup'], 65532)
        self.assertIn({'name': 'journal', 'secret': {'secretName': 'noa-journal-envoy', 'defaultMode': 288}}, gateway['volumes'])
        self.assertFalse(any(o['kind'] == 'Secret' for o in objects))

    def test_artifact_checksum_requires_one_exact_result_despite_docker_diagnostics(self):
        driver = self.driver()
        digest = 'a' * 64
        line = digest + '  /ioc_sidecar_core.so\n'
        self.assertEqual(driver.artifact_checksum('WARNING: platform differs\n' + line, '/ioc_sidecar_core.so'), digest)
        for output in ('WARNING: missing checksum', line + line, digest + '  /other.so\n'):
            with self.assertRaises(RuntimeError):
                driver.artifact_checksum(output, '/ioc_sidecar_core.so')

    def test_protected_noa_binds_moderator_and_exact_specialist_destinations(self):
        driver = self.driver()
        import chart_values
        identity = {'mas_id': 'mas', 'source_agent_id': 'noa-moderator', 'namespace': 'ioc-noa-demo',
                    'service_account': 'noa', 'deployment_uid': 'deployment-uid'}
        profiles = driver.profiles('mas', identity)
        self.assertEqual(set(profiles), SPECIALISTS | {'noa'})
        outbound = profiles['noa']['mediation']['outbound']['routes']
        self.assertEqual(len(outbound), 6)
        for route in outbound:
            self.assertEqual(route['source_mode'], 'istio_local_workload')
            self.assertEqual(route['local_workload'], identity)
            self.assertEqual(route['upstream_cluster'], 'outbound|8000||' + route['destination_agent_id'] + '.ioc-noa-demo.svc.cluster.local')
            self.assertNotIn('allow_insecure_local', route)
        for role in SPECIALISTS:
            for route in profiles[role]['mediation']['inbound']['routes']:
                self.assertEqual(route['source_uri_san'], 'spiffe://cluster.local/ns/ioc-noa-demo/sa/noa')
                self.assertNotIn('allow_insecure_local', route)
        values = chart_values.values(mas_id='mas', env={'DEMO_ADAPTER': 'envoy',
                                    'NOA_K8S_PROTECTED_LOCAL': 'true', 'NOA_K8S_JOURNAL_TLS': 'true'})
        objects = driver.helm_deploy.render(driver.command, resolved=values)[1]
        for name in SPECIALISTS | {'noa'}:
            pod = values['workloads'][name]['podSpec']
            self.assertEqual(pod['serviceAccountName'], name)
            self.assertFalse(pod['automountServiceAccountToken'])
            for container in pod['containers'] + pod.get('initContainers', []):
                self.assertFalse(container['securityContext']['allowPrivilegeEscalation'])
                self.assertEqual(container['securityContext']['capabilities']['drop'], ['ALL'])
        clickhouse = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'clickhouse-server')
        self.assertEqual(clickhouse['spec']['template']['spec']['containers'][0]['resources']['limits']['cpu'], '4')
        self.assertEqual(len([o for o in objects if o['kind'] == 'DestinationRule']), 3)
        self.assertEqual(len([o for o in objects if o['kind'] == 'NetworkPolicy']), 5)
        self.assertIn('spiffe://noa.local/journal/noa', values['journal']['writerIdentities'])
        import protected
        for env in ({'NOA_K8S_PROTECTED_LOCAL': 'yes'}, {'NOA_K8S_PROTECTED_LOCAL': 'true'},
                    {'NOA_K8S_PROTECTED_LOCAL': 'true', 'NOA_K8S_JOURNAL_TLS': 'true', 'DEMO_ADAPTER': 'shadi'}):
            with self.assertRaises(ValueError):
                protected.enabled(env)

    def test_packaged_chart_contains_the_exact_shared_wrapper(self):
        with tempfile.TemporaryDirectory() as directory:
            result = subprocess.run(['helm', 'package', str(DEMO / 'helm'), '--destination', directory],
                                    capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            archive = next(Path(directory).glob('*.tgz'))
            with tarfile.open(archive) as chart:
                packaged = chart.extractfile('ioc-noa-demo/files/execution.py').read()
            self.assertEqual(packaged, (ROOT / 'demos/docker-compose/noa/runtime/noa_demo/execution.py').read_bytes())

    def test_fixed_workloads_are_chart_templates_with_explicit_dependency_gates(self):
        values = yaml.safe_load((DEMO / 'helm/values.yaml').read_text())
        self.assertNotIn('platformObjects', values)
        self.assertNotIn('podSpec', values['workloads']['ioc-scale-cf-demo-ce'])
        objects = self.render()
        deployments = {o['metadata']['name']: o for o in objects if o['kind'] == 'Deployment'}
        for name in ('ioc-scale-cf-mgmt-svc', 'ioc-scale-cfn-svc', 'oxp-api'):
            init = deployments[name]['spec']['template']['spec']['initContainers'][0]
            self.assertEqual(init['command'], ['sh', '/scripts/init-postgres.sh', 'wait'])
        for name, state in (('otel-collector', 'ready'), ('event-exporter', 'schema')):
            init = deployments[name]['spec']['template']['spec']['initContainers'][0]
            self.assertEqual(init['command'], ['sh', '/scripts/wait-clickhouse.sh', state])

    def test_native_chart_packages_the_shared_execution_wrapper_and_secret_selectors(self):
        objects = self.render('--set', 'credentialsSecret=custom')
        script = next(o for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-runtime')
        canonical = ROOT / 'demos/docker-compose/noa/runtime/noa_demo/execution.py'
        self.assertEqual(script['data']['execution.py'], canonical.read_text())
        for workload in (o for o in objects if o['kind'] in ('Deployment', 'Job')):
            pod = workload['spec']['template']['spec']
            for container in pod.get('containers', []) + pod.get('initContainers', []):
                for entry in container.get('env', []):
                    secret = entry.get('valueFrom', {}).get('secretKeyRef')
                    if secret:
                        self.assertEqual(secret['name'], 'custom')

    def test_mas_and_ce_content_change_rolls_ce_without_restarting_stores(self):
        def annotations(mas_id):
            return {o['metadata']['name']: o['spec']['template']['metadata']['annotations']
                    for o in self.render('--set-string', 'mas.id=' + mas_id) if o['kind'] == 'Deployment'}
        first, second = annotations('first'), annotations('second')
        self.assertNotEqual(first['ioc-scale-cf-demo-ce'], second['ioc-scale-cf-demo-ce'])
        self.assertEqual(first['ioc-scale-db'], second['ioc-scale-db'])
        self.assertEqual(first['clickhouse-server'], second['clickhouse-server'])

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
        blocked = [dict(next(r for r in records if r['destinationAgentId'] == 'noa-concierge-agent'), appliedOutcome='APPLIED_OUTCOME_BLOCKED', upstreamInvocation='UPSTREAM_INVOCATION_STATE_NOT_CALLED')]
        snapshot = {name.removeprefix('noa-'): {'instance_id': 'test', 'count': 1} for name in SPECIALISTS}
        verification.assert_case('block', blocked, [], SPECIALISTS, before=snapshot, after=snapshot)
        with self.assertRaisesRegex(AssertionError, 'independent application execution'):
            verification.assert_case('block', blocked, [], SPECIALISTS)
        changed = {**snapshot, 'concierge-agent': {'instance_id': 'test', 'count': 2}}
        with self.assertRaisesRegex(AssertionError, 'real protected application'):
            verification.assert_case('block', blocked, [], SPECIALISTS, before=snapshot, after=changed)
        with self.assertRaises(AssertionError):
            verification.assert_case('block', blocked, spans[:1], SPECIALISTS, before=snapshot, after=snapshot)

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
                    for probe in ('livenessProbe', 'startupProbe', 'readinessProbe'):
                        self.assertEqual(container[probe]['httpGet']['path'], '/v1/settings')
                else:
                    self.assertNotIn('AUDIT_PERSISTENCE_MODE', entries, deployment['metadata']['name'])
        return selected

    def test_audit_boot_modes_and_defaults_reach_only_the_backend(self):
        modes = ['AUDIT_PERSISTENCE_MODE_' + suffix for suffix in
                 ('INTERNAL', 'NONE', 'CFN', 'INTERNAL_AND_CFN')]
        for adapter in ('envoy', 'shadi'):
            for mode in (*modes, None, ''):
                with self.subTest(adapter=adapter, mode=mode):
                    self.assertEqual(self.rendered_backend_mode(adapter, mode),
                                     mode or 'AUDIT_PERSISTENCE_MODE_INTERNAL')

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
        base = yaml.safe_load((ROOT / 'demos/mini-kube/noa/helm/values.yaml').read_text())['images']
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
        base = yaml.safe_load((ROOT / 'demos/mini-kube/noa/helm/values.yaml').read_text())['images']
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
        objects = [o for o in yaml.safe_load_all(result.stdout) if o]
        ce = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'ioc-scale-cf-demo-ce')['spec']['template']['spec']['containers'][0]
        self.assertTrue(ce['image'].endswith(':custom-tag'))
        self.assertIn({'name': 'CE_CONTEXT_WAIT', 'value': '2s'}, ce['env'])


class MinikubeDemoDispatchTest(unittest.TestCase):
    def setUp(self):
        image_keys = {'MEDIATION_CORE_IMAGE', 'FRONTEND_IMAGE', 'SIDECAR_IMAGE',
                      'TRACEPARENT_WASM_IMAGE', 'OPERATOR_IMAGE', 'SHADI_VERIFIER_IMAGE',
                      'SHADI_HOST_IMAGE', 'SLIM_MCP_HOST_IMAGE', 'MCP_GUARD_IMAGE'}
        self.env = {key: value for key, value in os.environ.items()
                    if key not in image_keys and not key.startswith(('DEMO_', 'NOA_K8S_', 'ENFORCEMENT_', 'CF_', 'OXP_'))}
        self.env.update(DEMO_ENV_FILE='/dev/null', NOA_K8S_LLM_ENV='/dev/null',
                        DEMO_CFN_DEPLOYMENT_ROOT=str(ROOT / 'tests/nonexistent-cf-fixture'))

    def render(self, adapter, mode='local', **environment):
        result = subprocess.run(['make', '--silent', 'demo', 'name=noa', 'adapter=' + adapter,
                                 'infra=mini-kube', 'images=' + mode, 'action=config'],
                                cwd=ROOT, capture_output=True, text=True, env=self.env | environment)
        self.assertEqual(result.returncode, 0, result.stderr)
        manifest = json.loads(result.stdout)
        self.assertEqual(manifest['kind'], 'List')
        self.assertFalse(any(o['kind'] == 'Secret' for o in manifest['items']))
        return manifest['items']

    def test_both_adapters_render_the_complete_native_stack_and_shared_configuration(self):
        workers = {'norm', 'embedding', 'mce', 'grouping', 'hierarchical-grouping',
                   'analysis', 'decision-block', 'stateful-eval'}
        specialists = {'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'}
        for adapter, receiver in (('envoy', 'envoy'), ('shadi', 'noa-mcp-host')):
            with self.subTest(adapter=adapter):
                objects = self.render(adapter, LOG_FORMAT='json', LOG_LEVEL='debug',
                                      NO_COLOR='1', DEMO_CE_LOG_FORMAT='console')
                deployments = {o['metadata']['name']: o for o in objects if o['kind'] == 'Deployment'}
                self.assertTrue(workers | specialists | {'noa', 'noa-ui', receiver,
                    'ioc-scale-cf-demo-ce', 'event-exporter', 'otel-collector',
                    'enforcement-mediation-core', 'rabbitmq', 'ioc-scale-cf-mgmt-plane-ui'} <= deployments.keys())
                images = next(o['data'] for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-images')
                self.assertEqual(images['noa'], 'ghcr.io/cisco-eti/oxp/container-images/noa-trip-planner-a2a:latest')
                self.assertEqual(images['demo-ce'], 'ghcr.io/cisco-eti/ioc-scale-cf-demo-ce/demo-ce:latest')
                self.assertEqual(images['event-exporter'], 'ghcr.io/cisco-eti/oxp/container-images/event-exporter:latest')
                for name in workers:
                    pod = deployments[name]['spec']['template']['spec']
                    container = pod['containers'][0]
                    self.assertNotIn('nodeSelector', pod)
                    self.assertEqual(container['envFrom'], [{'secretRef': {'name': 'demo-worker-env', 'optional': True}}])
                    entries = {e['name']: e for e in container['env']}
                    self.assertEqual(entries['API_BASE_URL']['value'], 'http://oxp-api:8000')
                    self.assertEqual(entries['RABBITMQ_PASSWORD']['valueFrom']['secretKeyRef']['key'], 'rabbitmq-password')
                receiver_containers = deployments[receiver]['spec']['template']['spec']['containers']
                mcp = next(c for c in receiver_containers if c['name'] == 'mcp-backend')
                self.assertEqual(mcp['image'], images['noa'])
                self.assertEqual(mcp['command'], ['/app/bin/mcp-server'])
                clickhouse = deployments['clickhouse-server']['spec']['template']['spec']['containers'][0]
                self.assertTrue(any(e['name'] == 'RABBITMQ_PASSWORD' for e in clickhouse['env']))
                self.assertTrue(any(m.get('subPath') == 'clickhouse-rabbitmq-config.xml' for m in clickhouse['volumeMounts']))
                if adapter == 'envoy':
                    self.assertEqual(deployments['noa']['spec']['template']['metadata']['annotations']['sidecar.istio.io/inject'], 'false')
                    for name in specialists | {'noa'}:
                        app = deployments[name]['spec']['template']['spec']['containers'][0]
                        self.assertEqual(app['image'], images['noa'])
                        self.assertEqual(app['command'], ['/app/bin/python', '/demo-runtime/noa_demo/execution.py'])
                    for name in specialists:
                        self.assertEqual(deployments[name]['spec']['template']['metadata']['labels']['istio.io/rev'], 'noa')
                def environment(name):
                    container = deployments[name]['spec']['template']['spec']['containers'][0]
                    return {e['name']: e.get('value') for e in container['env']}
                proxy = environment('envoy' if adapter == 'envoy' else 'enforcement-shadi-verifier')
                ce = environment('ioc-scale-cf-demo-ce')
                self.assertEqual(environment('ioc-scale-cf-mgmt-svc')['LOG_LEVEL'], 'WARNING')
                self.assertEqual({k: proxy.get(k) for k in ('LOG_FORMAT', 'LOG_LEVEL', 'NO_COLOR')},
                                 {'LOG_FORMAT': 'json', 'LOG_LEVEL': 'debug', 'NO_COLOR': '1'})
                self.assertEqual({k: ce.get(k) for k in ('LOG_FORMAT', 'LOG_LEVEL', 'NO_COLOR')},
                                 {'LOG_FORMAT': 'console', 'LOG_LEVEL': 'debug', 'NO_COLOR': '1'})
                self.assertFalse({'CE_EVIDENCE', 'CE_TOOL_PREFIX', 'CE_POLICY_FILE'} & ce.keys())
                self.assertEqual(ce['CE_MAS_FILE'], '/demo-state/mas-id')
                self.assertEqual(ce['CE_CONFIG_FILE'], '/etc/demo-ce/config.json')
                self.assertEqual(ce['ADVERTISED_GRPC_ADDRESS'], 'ioc-scale-cf-demo-ce:18001')
                self.assertEqual(ce['ADVERTISED_HEALTH_URL'].rstrip('/') + '/healthz', 'http://ioc-scale-cf-demo-ce:18000/healthz')
                health = deployments['ioc-scale-cf-demo-ce']['spec']['template']['spec']['containers'][0]['livenessProbe']
                self.assertEqual(health['httpGet']['path'], '/healthz')
                configs = next(o['data'] for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-configs')
                self.assertEqual(json.loads(configs['config.json']), json.loads((ROOT / 'demos/docker-compose/noa/config/config.json').read_text()))
                self.assertIn('http://ioc-scale-cf-demo-ce:18000/events', configs['event-rules.yaml'])
                self.assertIn('otlp/events', json.loads(configs['collector.json'])['service']['pipelines']['logs']['exporters'])

    def test_public_selectors_preserve_published_tags_and_explicit_digest_overrides(self):
        pinned = 'registry.example/custom@sha256:' + 'a' * 64
        for adapter, component, overrides, expected in (
                ('envoy', 'operator', {'ENFORCEMENT_OPERATOR_TAG': 'operator-test'}, 'registry.example/team/ioc-scaling-enforcement-proxy-operator:operator-test'),
                ('envoy', 'operator', {'OPERATOR_IMAGE': pinned}, pinned),
                ('shadi', 'slim-mcp-host', {'ENFORCEMENT_SLIM_MCP_HOST_TAG': 'release-test'}, 'registry.example/team/ioc-scaling-enforcement-proxy-slim-mcp-host:release-test'),
                ('shadi', 'slim-mcp-host', {'SLIM_MCP_HOST_IMAGE': pinned}, pinned)):
            with self.subTest(adapter=adapter, component=component, overrides=overrides):
                objects = self.render(adapter, 'pull', CF_REGISTRY='registry.example/team', **overrides)
                images = next(o['data'] for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-images')
                self.assertEqual(images[component], expected)
                self.assertEqual(images['mediation-core'], 'registry.example/team/ioc-scaling-enforcement-mediation:latest')
                if adapter == 'shadi':
                    self.assertEqual(images['shadi-host'], 'registry.example/team/ioc-scaling-enforcement-proxy-shadi-host:latest')
                    self.assertEqual(images['shadi-mas'], 'ioc-noa-mas-shadi:dev')
                    destination = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'noa-mcp-host')
                    self.assertEqual(destination['spec']['template']['spec']['containers'][0]['image'], images[component])


class PlatformTest(unittest.TestCase):
    def test_broker_recreates_bridge_on_every_start_without_waiting_for_workers(self):
        broker = next(o for o in self.objects() if o['kind'] == 'Deployment' and o['metadata']['name'] == 'rabbitmq')
        pod = broker['spec']['template']['spec']
        container = pod['containers'][0]
        self.assertEqual(container['lifecycle']['postStart']['exec']['command'], ['sh', '/scripts/init-oxp-rabbitmq.sh'])
        env = {e['name']: e for e in container['env']}
        self.assertEqual(env['RABBITMQ_HOST']['value'], '127.0.0.1')
        self.assertEqual(env['RABBITMQ_PASSWORD']['valueFrom']['secretKeyRef']['key'], 'rabbitmq-password')
        self.assertTrue(any(m['mountPath'] == '/scripts' and m.get('readOnly') for m in container['volumeMounts']))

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
                result = subprocess.run(['sh', str(DEMO / 'helm/files/init-oxp-rabbitmq.sh')], env=env,
                                        capture_output=True, text=True, timeout=10)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertTrue((root / (boot + '.binding')).exists(), 'Bridge missing after ' + boot)
            self.assertNotIn('list queues', (root / 'calls').read_text())
            self.assertEqual((root / 'calls').read_text().count('declare exchange'), 4)

    def objects(self, images=None, env=None, overrides=None):
        values = platform.values(images, env={} if env is None else env)
        values.update(overrides or {})
        result = subprocess.run(['helm', 'template', 'noa-demo', str(DEMO / 'helm'),
                                 '--namespace', 'ioc-noa-demo', '-f', '-'],
                                input=json.dumps(values), capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        names = set(platform.WORKERS) | {'rabbitmq', 'ioc-scale-cf-mgmt-plane-ui', 'demo-platform-configs'}
        return [o for o in yaml.safe_load_all(result.stdout) if o and
                (o['metadata']['name'] in names or o['kind'] == 'Job')]

    def test_postgres_initializer_is_idempotent_and_wait_mode_never_creates_databases(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for name, body in {
                'pg_isready': '#!/bin/sh\nexit 0\n',
                'sleep': '#!/bin/sh\nexit 0\n',
                'psql': '#!/bin/sh\n'
                        'case "$*" in\n'
                        ' *SELECT*) for db in cfn_mgmt cfn_audit cognition_store; do case "$*" in *"$db"*) test ! -f "$STATE/$db" || echo 1 ;; esac; done ;;\n'
                        ' *CREATE*) sql="$*"; db="${sql##*CREATE DATABASE }"; touch "$STATE/$db"; echo "$db" >> "$STATE/created" ;;\n'
                        'esac\n',
            }.items():
                path = root / name
                path.write_text(body)
                path.chmod(0o755)
            env = dict(os.environ, PATH=directory + os.pathsep + os.environ['PATH'],
                       STATE=directory, PGHOST='ioc-scale-db', PGUSER='demo')
            for mode in ('create', 'create', 'wait'):
                result = subprocess.run(['sh', str(DEMO / 'helm/files/init-postgres.sh'), mode],
                                        env=env, capture_output=True, text=True, timeout=10)
                self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((root / 'created').read_text().splitlines(),
                             ['cfn_mgmt', 'cfn_audit', 'cognition_store'])
            (root / 'pg_isready').write_text('#!/bin/sh\nexit 1\n')
            failed = subprocess.run(['sh', str(DEMO / 'helm/files/init-postgres.sh'), 'wait'],
                                    env=env, capture_output=True, text=True, timeout=10)
            self.assertNotEqual(failed.returncode, 0)
            self.assertIn('PostgreSQL readiness timed out', failed.stderr)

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
            objects = self.objects(env={'DEMO_CFN_DEPLOYMENT_ROOT': directory, 'MCE_CONFIG_FILE': './configs/mce.yaml'})
            config = next(o['data'] for o in objects if o['kind'] == 'ConfigMap')
            self.assertEqual(config['mce_config.yaml'], 'engine:\n  max_workers: 2\n')
            mce = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'mce')
            original = next(o for o in self.objects() if o['kind'] == 'Deployment' and o['metadata']['name'] == 'mce')
            self.assertNotEqual(mce['spec']['template']['metadata']['annotations'], original['spec']['template']['metadata']['annotations'])
            broker = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'rabbitmq')
            original_broker = next(o for o in self.objects() if o['kind'] == 'Deployment' and o['metadata']['name'] == 'rabbitmq')
            self.assertEqual(broker['spec']['template']['metadata']['annotations'], original_broker['spec']['template']['metadata']['annotations'])
            absolute = self.objects(env={'MCE_CONFIG_FILE': str(root / 'configs/mce.yaml')})
            self.assertEqual(next(o['data'] for o in absolute if o['kind'] == 'ConfigMap')['mce_config.yaml'], config['mce_config.yaml'])
            with self.assertRaisesRegex(FileNotFoundError, 'MCE_CONFIG_FILE'):
                platform.values(env={'DEMO_CFN_DEPLOYMENT_ROOT': directory, 'MCE_CONFIG_FILE': './missing.yaml'})

    def test_analysis_container_paths_and_queue_overrides_match_compose(self):
        settings = {'ANOMALY_CONFIG_FILE': '/image-config/anomaly.yaml',
                    'CONSISTENCY_CONFIG_FILE': '/image-config/consistency.yaml',
                    'NORMAL_BEHAVIOUR_CONFIG_FILE': '/image-config/normal.yaml',
                    'ANALYSIS_INPUT_QUEUE': 'custom-analysis', 'MCE_INPUT_QUEUE': 'custom-mce',
                    'MCE_OUTPUT_QUEUE': 'custom-output', 'GROUPING_INPUT_QUEUE': 'custom-grouping'}
        deployments = {o['metadata']['name']: o for o in self.objects(env=settings) if o['kind'] == 'Deployment'}
        for name, keys in {'analysis': ('ANOMALY_CONFIG_FILE', 'CONSISTENCY_CONFIG_FILE', 'NORMAL_BEHAVIOUR_CONFIG_FILE', 'ANALYSIS_INPUT_QUEUE'),
                           'mce': ('MCE_INPUT_QUEUE', 'MCE_OUTPUT_QUEUE'), 'grouping': ('GROUPING_INPUT_QUEUE',)}.items():
            container = deployments[name]['spec']['template']['spec']['containers'][0]
            env = {e['name']: e.get('value') for e in container['env']}
            for key in keys:
                self.assertEqual(env[key], settings[key])
            self.assertFalse(any(m['mountPath'].startswith('/image-config') for m in container['volumeMounts']))

    def test_explicit_resource_limited_profile_omits_only_analysis_workers(self):
        default = self.objects()
        reduced = self.objects(env={'NOA_K8S_ANALYSIS_WORKERS': 'false'})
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
        platform.initialize(cluster, self.objects(env={'NOA_K8S_ANALYSIS_WORKERS': 'false'}))
        self.assertEqual(cluster.kubectl.call_count, 2)
        self.assertTrue(any(arg.startswith('oxp-clickhouse-init-') for call in cluster.kubectl.call_args_list for arg in call.args))
        with self.assertRaises(ValueError):
            platform.values(env={'NOA_K8S_ANALYSIS_WORKERS': 'maybe'})

    def test_management_browser_urls_follow_forwarded_ports(self):
        objects = self.objects(env={'MGMT_PORT': '19000', 'CF_UI_PORT': '19001'})
        deployment = next(o for o in objects if o['kind'] == 'Deployment' and o['metadata']['name'] == 'ioc-scale-cf-mgmt-plane-ui')
        env = {e['name']: e.get('value') for e in deployment['spec']['template']['spec']['containers'][0]['env']}
        self.assertEqual(env['NEXT_PUBLIC_CFN_UI_API_BASE_URL'], 'http://127.0.0.1:19000')
        self.assertEqual(env['NEXTAUTH_URL'], 'http://127.0.0.1:19001')

    def test_jobs_are_bounded_and_content_addressed(self):
        objects = self.objects()
        files = next(o['data'] for o in objects if o['kind'] == 'ConfigMap')
        jobs = [o for o in objects if o['kind'] == 'Job']
        self.assertEqual(len(jobs), 3)
        for job in jobs:
            command = job['spec']['template']['spec']['containers'][0]['command']
            self.assertIn(Path(command[1]).name, files)
            self.assertEqual(job['spec']['backoffLimit'], 2)
            self.assertEqual(job['spec']['activeDeadlineSeconds'], 900)
            self.assertRegex(job['metadata']['name'], r'(oxp-(clickhouse|rabbitmq)|demo-postgres)-init-[a-f0-9]{10}$')
        changed = self.objects({'rabbitmq': 'rabbitmq:other'})
        self.assertNotEqual([j['metadata']['name'] for j in jobs], [j['metadata']['name'] for j in changed if j['kind'] == 'Job'])

    def test_initializer_names_are_stable_and_change_with_immutable_pod_inputs(self):
        def names(objects):
            return {o['metadata']['name'] for o in objects if o['kind'] == 'Job'}
        original = names(self.objects())
        self.assertEqual(original, names(self.objects()))
        changed = names(self.objects(overrides={'credentialsSecret': 'rotated-ref'}))
        self.assertTrue(original.isdisjoint(changed))

    def test_failed_initializer_is_reported_without_waiting_full_deadline(self):
        cluster = Mock()
        cluster.kubectl.return_value = json.dumps({'status': {'conditions': [{'type': 'Failed', 'status': 'True'}]}})
        with self.assertRaisesRegex(RuntimeError, 'initialization job failed'):
            platform.initialize(cluster, self.objects(env={'NOA_K8S_ANALYSIS_WORKERS': 'false'}))


if __name__ == "__main__":
    unittest.main()
