# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""NOA configuration, assembled manifests and shared environment contracts."""
import importlib.util
import functools
import hashlib
import io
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
    def test_unqualified_response_gate_requires_explicit_opt_in(self):
        self.assertEqual(settings.runtime({})['A2A_RESPONSE_ENABLED'], 'false')
        self.assertEqual(settings.runtime({'A2A_RESPONSE_ENABLED': 'true'})[
            'A2A_RESPONSE_ENABLED'], 'true')

    def test_response_publication_stays_off_for_other_adapters(self):
        for adapter in ('shadi', 'openshell'):
            runtime = settings.runtime({'A2A_RESPONSE_ENABLED': 'true', 'BOUNDARY_ACTIVITY_ENABLED': 'true'}, adapter)
            self.assertEqual(runtime.get('A2A_RESPONSE_ENABLED'), 'false')
            self.assertEqual(runtime.get('BOUNDARY_ACTIVITY_ENABLED'), 'false')

    def test_response_profile_allows_explicit_envoy_settings(self):
        runtime = settings.runtime({'A2A_RESPONSE_ENABLED': 'false', 'BOUNDARY_ACTIVITY_ENABLED': 'false',
                                    'BOUNDARY_HOLD_TIMEOUT': '8s', 'BOUNDARY_EXPORT_TIMEOUT': '2s',
                                    'BOUNDARY_DECISION_RESERVE': '3s', 'BOUNDARY_MAX_CONCURRENT': '4',
                                    'OTEL_SERVICE_NAME': 'custom-mas',
                                    'OTEL_EXPORTER_OTLP_TRACES_ENDPOINT': 'https://collector.example/v1/traces'})
        self.assertEqual(runtime.get('A2A_RESPONSE_ENABLED'), 'false')
        self.assertEqual(runtime.get('BOUNDARY_ACTIVITY_ENABLED'), 'false')
        self.assertEqual(runtime.get('BOUNDARY_HOLD_TIMEOUT'), '8s')
        self.assertEqual(runtime.get('BOUNDARY_EXPORT_TIMEOUT'), '2s')
        self.assertEqual(runtime.get('BOUNDARY_DECISION_RESERVE'), '3s')
        self.assertEqual(runtime.get('BOUNDARY_MAX_CONCURRENT'), '4')
        self.assertEqual(runtime.get('OTEL_SERVICE_NAME'), 'custom-mas')
        self.assertEqual(runtime.get('OTEL_EXPORTER_OTLP_TRACES_ENDPOINT'), 'https://collector.example/v1/traces')

    def test_demo_has_no_local_audit_service(self):
        objects = self.render()
        self.assertFalse(any(o['kind'] == 'Deployment' and
            o['spec']['template']['metadata']['labels']['app'] in ('mediation-core', 'postgres') for o in objects))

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


    def test_shared_components_use_compose_service_names(self):
        objects = self.render()
        for kind in ('Deployment', 'Service'):
            names = {o['metadata']['name'] for o in objects if o['kind'] == kind}
            self.assertFalse(({'ioc-scale-demo-noa-enforcement-mediation-core', 'ioc-scale-demo-noa-enforcement-postgres'} if kind == 'Deployment' else {'mediation-core', 'postgres'}) & names)
            self.assertFalse(any(n.startswith('enforcement-') for n in names))

    def test_cfn_audit_queue_defaults_have_no_local_persistence_destination(self):
        runtime = self.driver().settings.runtime({})
        self.assertEqual(runtime['AUDIT_QUEUE_CAPACITY'], '256')
        self.assertEqual(runtime['AUDIT_RPC_TIMEOUT'], '2s')
        self.assertFalse(any(key.startswith(('AUDIT_JOURNAL_', 'BFF_', 'DB_')) for key in runtime))


    def test_oxp_store_probe_uses_real_owner_id_after_bootstrap_and_keeps_process_liveness(self):
        from urllib.parse import parse_qs, urlsplit
        for mas_id in ('', 'canonical-owner/mas?scope=one&two'):
            objects = self.render('--set-string', 'mas.id=' + mas_id)
            app = next(o for o in objects if o['kind'] == 'Deployment' and o['spec']['template']['metadata']['labels']['app'] == 'ioc-analytics-api')['spec']['template']['spec']['containers'][0]
            self.assertEqual(app['livenessProbe']['httpGet']['path'], '/docs')
            for probe in ('startupProbe', 'readinessProbe'):
                path = app[probe]['httpGet']['path']
                if not mas_id:
                    self.assertEqual(path, '/docs')
                else:
                    parsed = urlsplit(path)
                    self.assertEqual(parsed.path, '/api/v1/cognition-store/findings')
                    self.assertEqual(parse_qs(parsed.query), {'mas_id': [mas_id], 'limit': ['1']})
                    self.assertEqual(app[probe]['timeoutSeconds'], 5)

    def test_artifact_checksum_requires_one_exact_result_despite_docker_diagnostics(self):
        driver = self.driver()
        digest = 'a' * 64
        line = digest + '  /ioc_sidecar_core.so\n'
        self.assertEqual(driver.artifact_checksum('WARNING: platform differs\n' + line, '/ioc_sidecar_core.so'), digest)
        for output in ('WARNING: missing checksum', line + line, digest + '  /other.so\n'):
            with self.assertRaises(RuntimeError):
                driver.artifact_checksum(output, '/ioc_sidecar_core.so')


    def test_proxy_qualification_compares_config_digest_for_docker_image_index(self):
        native_images = self.driver().native_images
        index_id = 'sha256:' + '1' * 64
        reference = 'registry.example/proxy@sha256:' + '2' * 64
        config = b'{"architecture":"arm64","os":"linux"}'
        config_digest = 'sha256:' + hashlib.sha256(config).hexdigest()
        registry_digest = config_digest

        def command(*args):
            if args == ('docker', 'image', 'inspect', 'proxy:demo'):
                return json.dumps([{'Id': index_id, 'Os': 'linux', 'Architecture': 'arm64'}])
            if args == ('crane', 'manifest', '--platform', 'linux/arm64', reference):
                return json.dumps({'config': {'digest': registry_digest}})
            if args[:5] == ('docker', 'image', 'save', '--platform', 'linux/arm64'):
                self.assertEqual((args[5], args[7]), ('-o', index_id))
                with tarfile.open(args[6], 'w') as archive:
                    manifest = json.dumps([{'Config': 'proxy-config.json'}]).encode()
                    for name, content in (('manifest.json', manifest), ('proxy-config.json', config)):
                        entry = tarfile.TarInfo(name)
                        entry.size = len(content)
                        archive.addfile(entry, io.BytesIO(content))
                return ''
            self.fail(f'unexpected image command: {args}')

        cluster = Mock()
        self.assertEqual(native_images.qualification_source(cluster, command, 'proxy:demo', reference, 'operator'),
                         (index_id, 'linux/arm64'))
        registry_digest = 'sha256:' + '3' * 64
        with self.assertRaisesRegex(ValueError, 'differs from the selected source image'):
            native_images.qualification_source(cluster, command, 'proxy:demo', reference, 'operator')

    def test_packaged_chart_contains_the_exact_native_wrapper(self):
        with tempfile.TemporaryDirectory() as directory:
            result = subprocess.run(['helm', 'package', str(DEMO / 'helm'), '--destination', directory],
                                    capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            archive = next(Path(directory).glob('*.tgz'))
            with tarfile.open(archive) as chart:
                packaged = chart.extractfile('ioc-noa-demo/files/execution.py').read()
            self.assertEqual(packaged, (DEMO / 'application/noa_demo/execution.py').read_bytes())

    def test_fixed_workloads_are_chart_templates_with_explicit_dependency_gates(self):
        values = yaml.safe_load((DEMO / 'helm/values.yaml').read_text())
        self.assertNotIn('platformObjects', values)
        self.assertNotIn('podSpec', values['workloads']['ioc-scale-cf-demo-ce'])
        objects = self.render()
        deployments = {o['spec']['template']['metadata']['labels']['app']: o for o in objects if o['kind'] == 'Deployment'}
        for name in ('ioc-scale-cf-mgmt-svc', 'ioc-scale-cfn-svc', 'ioc-analytics-api'):
            init = deployments[name]['spec']['template']['spec']['initContainers'][0]
            self.assertEqual(init['command'], ['sh', '/scripts/init-postgres.sh', 'wait'])
        for name, state in (('otel-collector', 'ready'), ('event-exporter', 'schema')):
            init = deployments[name]['spec']['template']['spec']['initContainers'][0]
            self.assertEqual(init['command'], ['sh', '/scripts/wait-clickhouse.sh', state])

    def test_native_chart_packages_its_execution_wrapper_and_secret_selectors(self):
        objects = self.render('--set', 'credentialsSecret=custom')
        script = next(o for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-runtime')
        canonical = DEMO / 'application/noa_demo/execution.py'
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
            return {o['spec']['template']['metadata']['labels']['app']: o['spec']['template']['metadata']['annotations']
                    for o in self.render('--set-string', 'mas.id=' + mas_id) if o['kind'] == 'Deployment'}
        first, second = annotations('first'), annotations('second')
        self.assertNotEqual(first['ioc-scale-cf-demo-ce'], second['ioc-scale-cf-demo-ce'])
        self.assertEqual(first['ioc-scale-db'], second['ioc-scale-db'])
        self.assertEqual(first['clickhouse-server'], second['clickhouse-server'])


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
        noa = next(o for o in objects if o['kind'] == 'Deployment' and o['spec']['template']['metadata']['labels']['app'] == 'noa')
        container = noa['spec']['template']['spec']['containers'][0]
        self.assertEqual(container['image'], 'example/noa@sha256:'+'a'*64)
        self.assertTrue(all(e['valueFrom']['secretKeyRef']['name'] == 'custom' for e in container['env'] if 'valueFrom' in e))

    def test_verification_rejects_executed_blocks_and_uncorrelated_allows(self):
        self.assertTrue((DEMO / 'verification/verify.py').is_file(), 'Kubernetes NOA verification is missing')
        spec = importlib.util.spec_from_file_location('noa_minikube_verification', DEMO / 'verification/verify.py')
        verification = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(verification)
        aliases = {name:name for name in (*SPECIALISTS, 'noa-moderator','noa-mcp','noa-llm')}
        identities = verification._identity.DeploymentIdentity('fixture-mas', aliases)
        verification.assert_case = functools.partial(verification.assert_case, identities=identities)
        records = [{'masId':'fixture-mas', 'sourceAgentId':'noa-moderator', 'traceId': 'a'*32, 'spanId': str(i)*16, 'destinationAgentId': role,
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
            noa = next(o for o in objects if o['kind'] == 'Deployment' and o['spec']['template']['metadata']['labels']['app'] == 'noa')
            self.assertEqual(noa['spec']['template']['spec']['containers'][0]['image'], expected)
            images = next(o['data'] for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-images')
            self.assertEqual(images['noa'], expected)
            self.assertTrue(all(isinstance(v,str) for v in images.values()))

    def containerd_cluster(self):
        return Mock(context='ioc-istio-qualification', kubectl=Mock(return_value=json.dumps({
            'items': [{'status': {'nodeInfo': {'containerRuntimeVersion': 'containerd://2.2.1'}}}]})))

    def test_docker_profiles_are_refused_before_start_or_mutation(self):
        demo = self.driver()
        for adapter in ('envoy', 'shadi', 'openshell'):
            for host in ('Running', 'Stopped'):
                with self.subTest(adapter=adapter, host=host):
                    calls = []
                    def command(*args, **kwargs):
                        calls.append(args)
                        if args[:3] == ('minikube', 'profile', 'list'):
                            return json.dumps({'valid': [{'Name': 'ioc-istio-qualification',
                                'Config': {'KubernetesConfig': {'ContainerRuntime': 'docker'}}}], 'invalid': []})
                        if args[:2] == ('minikube', 'status'):
                            return json.dumps({'Host': host})
                        return '{"memory":10737418240,"cpus":8000000000}'
                    with patch.object(demo, 'ADAPTER', adapter), patch.object(demo, 'command', command), \
                         patch.object(demo.helm_deploy, 'install_istio'):
                        with self.assertRaisesRegex(ValueError, 'containerd.*separate.*NOA_K8S_PROFILE'):
                            demo.cluster_up(self.containerd_cluster())
                    self.assertFalse(any(c[:2] in (('minikube', 'start'), ('docker', 'update')) for c in calls))

    def test_new_envoy_and_shadi_profiles_explicitly_start_containerd(self):
        demo = self.driver()
        for adapter in ('envoy', 'shadi'):
            with self.subTest(adapter=adapter):
                calls = []
                def command(*args, **kwargs):
                    calls.append(args)
                    if args[:3] == ('minikube', 'profile', 'list'):
                        return '{"valid":[],"invalid":[]}'
                    if args[:2] == ('minikube', 'status'):
                        return '{}'
                    return '{"memory":10737418240,"cpus":8000000000}'
                with patch.object(demo, 'ADAPTER', adapter), patch.object(demo, 'command', command), \
                     patch.object(demo.helm_deploy, 'install_istio'):
                    demo.cluster_up(self.containerd_cluster())
                start = next(c for c in calls if c[:2] == ('minikube', 'start'))
                self.assertIn('--container-runtime=containerd', start)
                self.assertIn('--kubernetes-version=v1.35.1', start)

    def test_existing_minikube_profile_gets_required_resources_without_recreation(self):
        from types import SimpleNamespace
        demo = self.driver()
        calls = []
        def command(*args, **kwargs):
            calls.append(args)
            if args[:3] == ('minikube', 'profile', 'list'):
                return '{"valid":[],"invalid":[]}'
            if args[:2] == ('docker', 'inspect'):
                return '{"memory":6442450944,"cpus":4000000000}'
            return ''
        with patch.object(demo, 'command', command), patch.object(demo.helm_deploy, 'install_istio'):
            demo.cluster_up(self.containerd_cluster())
        self.assertTrue(any(c[:2] == ('docker', 'update') and '--memory' in c and '--cpus' in c for c in calls))
        update = next(c for c in calls if c[:2] == ('docker', 'update'))
        self.assertEqual(update[update.index('--memory') + 1], '10g')
        self.assertEqual(update[update.index('--memory-swap') + 1], '10g')
        self.assertEqual(update[update.index('--cpus') + 1], '8')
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
                    if args[:3] == ('minikube', 'profile', 'list'):
                        return '{"valid":[],"invalid":[]}'
                    if args[:2] == ('minikube', 'status'):
                        return status
                    if args[:2] == ('docker', 'inspect'):
                        return '{"memory":8589934592,"cpus":6000000000}'
                    return ''
                with patch.object(demo, 'command', command), patch.object(demo.helm_deploy, 'install_istio'):
                    demo.cluster_up(self.containerd_cluster())
                self.assertEqual(sum(c[:2] == ('minikube', 'start') for c in calls), int(should_start))


class NoaSettingsTest(unittest.TestCase):
    def test_local_build_defaults_have_native_repositories_for_both_adapters(self):
        refs = settings.images({}, {'DEMO_IMAGES': 'local'})
        for key in settings.ENFORCEMENT_IMAGES:
            self.assertEqual(refs[key], 'ioc-noa-mini-kube-' + key + ':dev', key)
        spec = importlib.util.spec_from_file_location('native_image_facts', DEMO / 'runtime/shadi.py')
        facts = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(facts)
        self.assertEqual(facts.IMAGES['shadi-mas'], 'ioc-noa-mini-kube-shadi-mas:dev')

    def test_native_local_defaults_preserve_tags_explicit_owners_and_pull_references(self):
        refs = settings.images({}, {'DEMO_IMAGES': 'local', 'ENFORCEMENT_OPERATOR_TAG': 'current',
                                    'SHADI_HOST_IMAGE': 'owner/host:qualified',
                                    'NOA_K8S_IMAGE_PLUGIN': 'owner/plugin:native'})
        self.assertEqual(refs['operator'], 'ioc-noa-mini-kube-operator:current')
        self.assertEqual(refs['shadi-host'], 'owner/host:qualified')
        self.assertEqual(refs['plugin'], 'owner/plugin:native')
        refs = settings.images({}, {'DEMO_IMAGES': 'pull', 'CF_REGISTRY': 'registry.example/team',
                                    'ENFORCEMENT_OPERATOR_TAG': 'published'})
        self.assertEqual(refs['operator'], 'registry.example/team/ioc-operator:published')
        with tempfile.TemporaryDirectory() as temporary:
            owner = Path(temporary) / 'native.env'
            owner.write_text('DEMO_IMAGES=local\nOPERATOR_IMAGE=owner/operator:explicit\n')
            refs = settings.images({}, settings.environment(owner, {}))
            self.assertEqual(refs['operator'], 'owner/operator:explicit')



    def test_explicit_environment_does_not_inherit_process_image_overrides(self):
        with patch.dict(settings.os.environ, {'SHADI_VERIFIER_IMAGE': 'registry.invalid/ambient:latest'}):
            mode, refs = settings.enforcement_selection({'DEMO_IMAGES': 'pull', 'CF_REGISTRY': 'registry.example/team'})
        self.assertEqual(mode, 'pull')
        self.assertEqual(refs['shadi-verifier'], 'registry.example/team/ioc-shadi-verifier:latest')

    def test_legacy_enforcement_image_aliases_are_ignored_in_shell_and_files(self):
        legacy = {name: 'registry.invalid/legacy:must-not-select' for name in (
            'DEMO_SIDECAR_IMAGE',
            'DEMO_WASM_IMAGE', 'DEMO_SHADI_VERIFIER_IMAGE', 'DEMO_SHADI_HOST_IMAGE')}
        canonical = {name: 'registry.example/current-' + key + ':selected'
                     for key, name in settings.ENFORCEMENT_IMAGES.items()}
        with tempfile.TemporaryDirectory() as directory:
            legacy_file = Path(directory) / 'legacy.env'
            legacy_file.write_text(''.join(name + '=' + value + '\n' for name, value in legacy.items()))
            for mode in ('local', 'pull'):
                _, expected = settings.enforcement_selection({'DEMO_IMAGES': mode})
                with self.subTest(mode=mode, source='shell'):
                    _, actual = settings.enforcement_selection({'DEMO_IMAGES': mode,
                        'ENFORCEMENT_DISABLE_LEGACY_IMAGES': 'false', **legacy})
                    self.assertEqual(actual, expected)
                with self.subTest(mode=mode, source='dotenv'):
                    _, actual = settings.enforcement_selection({'_enforcement_files': [str(legacy_file)],
                        '_enforcement_shell': {'DEMO_IMAGES': mode, 'ENFORCEMENT_DISABLE_LEGACY_IMAGES': 'false'}})
                    self.assertEqual(actual, expected)
                with self.subTest(mode=mode, source='canonical'):
                    _, actual = settings.enforcement_selection({'DEMO_IMAGES': mode, **legacy, **canonical})
                    self.assertEqual(actual, {key: canonical[name] for key, name in settings.ENFORCEMENT_IMAGES.items()})

    def test_event_exporter_ignores_removed_demo_tag_alias(self):
        base = {'event-exporter': 'registry.example/native-exporter:pinned'}
        self.assertEqual(settings.images(base, {'DEMO_EVENT_EXPORTER_TAG': 'obsolete'})['event-exporter'], settings.DEFAULTS['event_exporter_image'])
        self.assertEqual(settings.images({}, {'DEMO_EVENT_EXPORTER_TAG': 'obsolete'})['event-exporter'], settings.DEFAULTS['event_exporter_image'])
        env = {'DEMO_EVENT_EXPORTER_TAG': 'obsolete', 'SCOPE_EVENT_EXPORTER_IMG_TAG': 'native', 'SCOPE_REGISTRY': 'registry.example/scope'}
        self.assertEqual(settings.images(base, env)['event-exporter'], 'registry.example/scope/scope-cognition-fabric-event-exporter:native')

    def test_native_owner_file_controls_published_and_local_image_selection(self):
        with tempfile.TemporaryDirectory() as temporary:
            owner = Path(temporary) / 'native.env'
            owner.write_text('DEMO_IMAGES="pull" # native published images\nCF_REGISTRY=registry.example/team\nENFORCEMENT_SHADI_TAG=native-release\nENFORCEMENT_SLIM_MCP_HOST_TAG=mcp-release\n')
            env = settings.environment(owner, {})
            refs = settings.images({}, env)
            self.assertEqual(refs['shadi-verifier'], 'registry.example/team/ioc-shadi-verifier:native-release')
            self.assertEqual(refs['slim-mcp-host'], 'registry.example/team/ioc-slim-mcp-host:mcp-release')
            env = settings.environment(owner, {'DEMO_IMAGES': 'local'})
            self.assertEqual(settings.images({}, env)['shadi-verifier'], 'ioc-noa-mini-kube-shadi-verifier:native-release')

    def test_native_file_and_shell_precedence_is_data_only(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            foreign = root / 'foreign.env'
            foreign.write_text('AI_GATEWAY_BASE_URL=https://foreign/v1\nAI_GATEWAY_API_KEY=foreign\n')
            native = root / 'native.env'
            native.write_text("AI_GATEWAY_API_KEY='$(never-execute)'\nDEMO_MAS_IMAGE=repo/mas:latest\nNOA_LLM_MODEL=native-model\nCE_CONTEXT_WAIT=1s\n")
            env = settings.environment(native, {'DEMO_CFN_DEPLOYMENT_ROOT': str(root), 'DEMO_ENV_FILE': str(foreign), 'NOA_LLM_MODEL': 'shell-model'})
            self.assertEqual(env['AI_GATEWAY_API_KEY'], '$(never-execute)')
            self.assertNotIn('AI_GATEWAY_BASE_URL', env)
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
        env = {'SCOPE_REGISTRY': 'registry.example/scope', 'SCOPE_EVENT_EXPORTER_IMG_TAG': 'latest'}
        self.assertEqual(settings.images(base, env)['event-exporter'], 'registry.example/scope/scope-cognition-fabric-event-exporter:latest')
        env['DEMO_EVENT_EXPORTER_IMAGE'] = 'private.example/exporter@sha256:' + 'a' * 64
        self.assertEqual(settings.images(base, env)['event-exporter'], env['DEMO_EVENT_EXPORTER_IMAGE'])
        env['SCOPE_ANALYTICS_API_IMAGE'] = 'registry.example/scope/analytics:v1'
        env['SCOPE_EVENT_EXPORTER_IMAGE'] = 'registry.example/scope/exporter:v1'
        refs = settings.images(base, env)
        self.assertEqual(refs['oxp'], env['SCOPE_ANALYTICS_API_IMAGE'])
        self.assertEqual(refs['event-exporter'], env['SCOPE_EVENT_EXPORTER_IMAGE'])
        env['NOA_K8S_IMAGE_EVENT_EXPORTER'] = 'local/exporter:dev'
        self.assertEqual(settings.images(base, env)['event-exporter'], 'local/exporter:dev')

    def test_native_helm_override_keeps_standard_image_tag_shape(self):
        import subprocess
        result = subprocess.run(['helm', 'template', 'noa-demo', str(ROOT / 'demos/mini-kube/noa/helm'), '--namespace', 'ioc-noa-demo', '--set-string', 'images.demo-ce.tag=custom-tag', '--set-string', 'environment.CE_CONTEXT_WAIT=2s'], text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        objects = [o for o in yaml.safe_load_all(result.stdout) if o]
        ce = next(o for o in objects if o['kind'] == 'Deployment' and o['spec']['template']['metadata']['labels']['app'] == 'ioc-scale-cf-demo-ce')['spec']['template']['spec']['containers'][0]
        self.assertTrue(ce['image'].endswith(':custom-tag'))
        self.assertIn({'name': 'CE_CONTEXT_WAIT', 'value': '2s'}, ce['env'])


class MinikubeDemoDispatchTest(unittest.TestCase):
    def setUp(self):
        image_keys = {'SIDECAR_IMAGE',
                      'TRACEPARENT_WASM_IMAGE', 'OPERATOR_IMAGE', 'SHADI_VERIFIER_IMAGE',
                      'SHADI_HOST_IMAGE', 'SLIM_MCP_HOST_IMAGE', 'MCP_GUARD_IMAGE'}
        self.env = {key: value for key, value in os.environ.items()
                    if key not in image_keys and not key.startswith(('DEMO_', 'NOA_K8S_', 'ENFORCEMENT_', 'CF_', 'OXP_'))}
        self.env.update(PYTHON=sys.executable, DEMO_ENV_FILE='/dev/null', NOA_K8S_LLM_ENV='/dev/null',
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
        workers = {'norm'}
        specialists = {'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent'}
        for adapter, receiver in (('envoy', 'noa-mcp'), ('shadi', 'noa-mcp')):
            with self.subTest(adapter=adapter):
                objects = self.render(adapter, LOG_FORMAT='json', LOG_LEVEL='debug',
                                      NO_COLOR='1', DEMO_CE_LOG_FORMAT='console', CF_ENFORCEMENT_TIMEOUT='750ms')
                deployments = {o['spec']['template']['metadata']['labels']['app']: o for o in objects if o['kind'] == 'Deployment'}
                self.assertTrue(workers | specialists | {'noa', 'noa-ui', receiver,
                    'ioc-scale-cf-demo-ce', 'event-exporter', 'otel-collector',
                    'rabbitmq', 'ioc-scale-cf-mgmt-plane-ui'} <= deployments.keys())
                images = next(o['data'] for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-images')
                self.assertEqual(images['noa'], 'ghcr.io/ioc-project/noa-trip-planner-a2a:latest')
                self.assertEqual(images['demo-ce'], 'ghcr.io/ioc-project/ioc-scale-cf-demo-ce/demo-ce:latest')
                self.assertEqual(images['event-exporter'], 'ghcr.io/ioc-project/container-images/scope-cognition-fabric-event-exporter:latest')
                for name in workers:
                    pod = deployments[name]['spec']['template']['spec']
                    container = pod['containers'][0]
                    self.assertNotIn('nodeSelector', pod)
                    self.assertEqual(container['envFrom'], [{'secretRef': {'name': 'demo-worker-env', 'optional': True}}])
                    entries = {e['name']: e for e in container['env']}
                    self.assertEqual(entries['API_BASE_URL']['value'], 'http://ioc-analytics-api:8000')
                    self.assertEqual(entries['RABBITMQ_PASSWORD']['valueFrom']['secretKeyRef']['key'], 'rabbitmq-password')
                receiver_containers = deployments[receiver]['spec']['template']['spec']['containers']
                mcp = next(c for c in receiver_containers if c['name'] == 'app')
                if adapter == 'shadi':
                    self.assertEqual(mcp['image'], images['shadi-mas'])
                    self.assertEqual(mcp['command'], ['/app/bin/python', '-m', 'noa_demo.shadi_mcp'])
                    caller = next(o for o in objects if o['kind'] == 'Service' and o['metadata']['name'] == 'noa')
                    self.assertEqual(caller['spec']['ports'][0]['targetPort'], 18080)
                else:
                    self.assertEqual(mcp['image'], images['noa'])
                    self.assertEqual(mcp['command'], ['/app/bin/mcp-server'])
                clickhouse = deployments['clickhouse-server']['spec']['template']['spec']['containers'][0]
                self.assertTrue(any(e['name'] == 'RABBITMQ_PASSWORD' for e in clickhouse['env']))
                self.assertTrue(any(m.get('subPath') == 'clickhouse-rabbitmq-config.xml' for m in clickhouse['volumeMounts']))
                if adapter == 'envoy':
                    self.assertNotEqual(deployments['noa']['spec']['template']['metadata']['annotations'].get('sidecar.istio.io/inject'), 'false')
                    for name in specialists | {'noa-moderator'}:
                        app = deployments[name]['spec']['template']['spec']['containers'][0]
                        self.assertEqual(app['image'], images['noa'])
                        self.assertEqual(app['command'], ['/app/bin/python', '/demo-runtime/noa_demo/execution.py'])
                    self.assertEqual(deployments['noa']['spec']['template']['spec']['containers'][0]['command'], ['/app/bin/python', '/demo-runtime/noa_demo/ingress.py'])
                    for name in specialists:
                        self.assertEqual(deployments[name]['spec']['template']['metadata']['labels']['istio.io/rev'], 'noa')
                def environment(name):
                    container = deployments[name]['spec']['template']['spec']['containers'][0]
                    return {e['name']: e.get('value') for e in container['env']}
                cf_runtime = settings.runtime({'CF_ENFORCEMENT_TIMEOUT': '750ms'}, adapter)
                ce = environment('ioc-scale-cf-demo-ce')
                self.assertEqual(environment('ioc-scale-cf-mgmt-svc')['LOG_LEVEL'], 'WARNING')
                for name in specialists|{'noa'}:
                    self.assertNotIn('CF_ENFORCEMENT_ADDRESS',environment(name))
                self.assertNotIn('envoy',deployments)
                self.assertNotIn('enforcement-shadi-verifier',deployments)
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
                self.assertEqual(json.loads(configs['config.json']), {'rules': [], 'content_rules': []})
                self.assertIn('http://ioc-scale-cf-demo-ce:18000/events', configs['event-rules.yaml'])
                self.assertIn('otlp/events', json.loads(configs['collector.json'])['service']['pipelines']['logs']['exporters'])

    def test_public_selectors_preserve_published_tags_and_explicit_digest_overrides(self):
        pinned = 'registry.example/custom@sha256:' + 'a' * 64
        for adapter, component, overrides, expected in (
                ('envoy', 'operator', {'ENFORCEMENT_OPERATOR_TAG': 'operator-test'}, 'registry.example/team/ioc-operator:operator-test'),
                ('envoy', 'operator', {'OPERATOR_IMAGE': pinned}, pinned),
                ('shadi', 'slim-mcp-host', {'ENFORCEMENT_SLIM_MCP_HOST_TAG': 'release-test'}, 'registry.example/team/ioc-slim-mcp-host:release-test'),
                ('shadi', 'slim-mcp-host', {'SLIM_MCP_HOST_IMAGE': pinned}, pinned)):
            with self.subTest(adapter=adapter, component=component, overrides=overrides):
                objects = self.render(adapter, 'pull', CF_REGISTRY='registry.example/team', **overrides)
                images = next(o['data'] for o in objects if o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'demo-images')
                self.assertEqual(images[component], expected)
                self.assertNotIn('mediation-core', images)
                if adapter == 'shadi':
                    self.assertEqual(images['shadi-host'], 'registry.example/team/ioc-shadi-host:latest')
                    self.assertEqual(images['shadi-mas'], 'ioc-noa-mini-kube-shadi-mas:dev')
                    destination = next(o for o in objects if o['kind'] == 'Deployment' and o['spec']['template']['metadata']['labels']['app'] == 'noa-mcp')
                    self.assertEqual(destination['spec']['template']['spec']['containers'][0]['image'], images['shadi-mas'])
                    self.assertEqual(next(e['value'] for e in destination['spec']['template']['spec']['containers'][0]['env'] if e['name']=='SHADI_MCP_HOST_SERVICE'),'noa-mcp-host')


class PlatformTest(unittest.TestCase):
    def test_broker_recreates_bridge_on_every_start_without_waiting_for_workers(self):
        broker = next(o for o in self.objects() if o['kind'] == 'Deployment' and o['spec']['template']['metadata']['labels']['app'] == 'rabbitmq')
        pod = broker['spec']['template']['spec']
        container = pod['containers'][0]
        self.assertEqual(container['lifecycle']['postStart']['exec']['command'], ['sh', '/scripts/init-scope-rabbitmq.sh'])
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
                result = subprocess.run(['sh', str(DEMO / 'helm/files/init-scope-rabbitmq.sh')], env=env,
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
                (o.get('spec', {}).get('template', {}).get('metadata', {}).get('labels', {}).get('app', o['metadata']['name']) in names or o['kind'] == 'Job')]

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
            # Keep the negative readiness probe in-process: 180 external stubs
            # can exceed the test deadline on sandboxed or loaded runners.
            failed = subprocess.run(['sh', '-c',
                                     'pg_isready() { return 1; }; sleep() { :; }; . "$1"',
                                     'readiness-test', str(DEMO / 'helm/files/init-postgres.sh')],
                                    env=env, capture_output=True, text=True, timeout=10)
            self.assertNotEqual(failed.returncode, 0)
            self.assertIn('PostgreSQL readiness timed out', failed.stderr)

    def test_image_selectors_match_compose_and_explicit_override(self):
        images = platform.image_sources({'CF_REGISTRY': 'registry.example/cf', 'CF_UI_TAG': 'v2',
                                         'SCOPE_REGISTRY': 'registry.example/scope', 'SCOPE_IMG_TAG': 'v3'})
        self.assertEqual(images['mgmt-ui'], 'registry.example/cf/ioc-scale-cf-ui:v2')
        self.assertEqual(images['scope-norm'], 'registry.example/scope/scope-norm-worker:v3')
        self.assertEqual(platform.image_sources({'NOA_K8S_IMAGE_SCOPE_NORM': 'override/norm@sha256:abc'})['scope-norm'],
                         'override/norm@sha256:abc')

    def test_retired_mce_configuration_does_not_enter_rendered_resources(self):
        objects = self.objects(env={'MCE_CONFIG_FILE': '/does/not/exist.yaml'})
        self.assertNotIn('mce_config.yaml', json.dumps(objects))
        self.assertFalse(any(o['kind'] == 'Deployment' and
                             o['spec']['template']['metadata']['labels']['app'] == 'mce' for o in objects))

    def test_norm_concurrency_is_configurable_without_retired_worker_options(self):
        objects = self.objects(env={'NORM_MAX_INFLIGHT_MESSAGES': '7', 'MCE_INPUT_QUEUE': 'retired'})
        norm = next(o for o in objects if o['kind'] == 'Deployment' and
                    o['spec']['template']['metadata']['labels']['app'] == 'norm')
        env = {e['name']: e.get('value') for e in norm['spec']['template']['spec']['containers'][0]['env']}
        self.assertEqual(env['MAX_INFLIGHT_MESSAGES'], '7')
        self.assertNotIn('MCE_INPUT_QUEUE', env)

    def test_explicit_resource_limited_profile_omits_only_analysis_workers(self):
        default = self.objects()
        reduced = self.objects(env={'NOA_K8S_ANALYSIS_WORKERS': 'false'})
        omitted = {(o['kind'], o['metadata']['name']) for o in default} - {(o['kind'], o['metadata']['name']) for o in reduced}
        self.assertEqual(omitted, {('Deployment', 'ioc-scale-oxp-' + name) for name in platform.WORKERS})
        self.assertTrue(any(o['kind'] == 'Job' for o in reduced))
        self.assertTrue(any(o['metadata']['name'] == 'rabbitmq' for o in reduced))
        reduced_broker = next(o for o in reduced if o['kind'] == 'Deployment' and o['spec']['template']['metadata']['labels']['app'] == 'rabbitmq')
        self.assertNotIn('lifecycle', reduced_broker['spec']['template']['spec']['containers'][0])
        binding = next(o for o in reduced if o['kind'] == 'Job' and o['metadata']['name'].startswith('scope-rabbitmq-init-'))
        self.assertTrue(binding['spec']['suspend'])
        self.assertFalse(any(o['spec'].get('suspend') for o in default if o['kind'] == 'Job'))
        cluster = Mock()
        cluster.kubectl.return_value = json.dumps({"status": {"conditions": [{"type": "Complete", "status": "True"}]}})
        platform.initialize(cluster, self.objects(env={'NOA_K8S_ANALYSIS_WORKERS': 'false'}))
        self.assertEqual(cluster.kubectl.call_count, 2)
        self.assertTrue(any(arg.startswith('scope-clickhouse-init-') for call in cluster.kubectl.call_args_list for arg in call.args))
        with self.assertRaises(ValueError):
            platform.values(env={'NOA_K8S_ANALYSIS_WORKERS': 'maybe'})

    def test_management_browser_urls_follow_forwarded_ports(self):
        objects = self.objects(env={'MGMT_PORT': '19000', 'CF_UI_PORT': '19001'})
        deployment = next(o for o in objects if o['kind'] == 'Deployment' and o['spec']['template']['metadata']['labels']['app'] == 'ioc-scale-cf-mgmt-plane-ui')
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
            self.assertRegex(job['metadata']['name'], r'(scope-(clickhouse|rabbitmq)|demo-postgres)-init-[a-f0-9]{10}$')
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
