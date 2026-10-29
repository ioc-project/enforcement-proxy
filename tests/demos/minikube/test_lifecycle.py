"""NOA onboarding, Helm ownership, cleanup and image preparation."""
import importlib.util
from copy import deepcopy
import json
from pathlib import Path
import unittest
import sys
from unittest.mock import Mock, patch


ROOT = Path(__file__).resolve().parents[3]
spec = importlib.util.spec_from_file_location('noa_adoption', ROOT / 'demos/mini-kube/noa/runtime/adoption.py')
adoption = importlib.util.module_from_spec(spec)
spec.loader.exec_module(adoption)
spec = importlib.util.spec_from_file_location('noa_helm_ownership', ROOT / 'demos/mini-kube/noa/runtime/helm_deploy.py')
helm = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helm)
sys.path.insert(0, str(ROOT / 'demos/mini-kube/noa/runtime'))
import chart_values
import onboarding
SPEC = importlib.util.spec_from_file_location('minikube_image_driver', ROOT / 'demos/mini-kube/noa/runtime/run.py')
driver = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(driver)


class AdoptionTest(unittest.TestCase):
    def test_secure_activation_passes_each_writer_secret_by_reference_to_operator(self):
        import envoy
        captured = {}
        def command(*args, **kwargs):
            if args[:2] == ('helm', 'version'):
                return 'v4.0.0'
            if args[:3] == ('helm', 'upgrade', '--install'):
                captured.update(json.loads(Path(args[args.index('-f') + 1]).read_text()))
            return ''
        cluster = Mock(context='ioc-noa-test')
        cluster.kubectl.return_value = '{"items": []}'
        with patch.dict(driver.ENV, {'NOA_K8S_JOURNAL_TLS': 'true', 'AI_GATEWAY_BASE_URL': 'https://example.test'}), \
             patch.object(driver, 'ADAPTER', 'envoy'), patch.object(driver, 'command', side_effect=command), \
             patch.object(envoy, 'credentials_secret', return_value={}), \
             patch.object(driver.helm_deploy, 'operator_crd_create', return_value=True), \
             patch.object(driver.helm_deploy, 'install'), patch.object(driver, 'wait_proxies'):
            driver.activate(cluster, {'operator': 'localhost:5000/operator@sha256:' + 'a'*64}, 'real-mas')
        operator = captured['operator']
        runtime = operator['runtime']
        self.assertEqual(runtime['AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL'], 'false')
        self.assertEqual(runtime['AUDIT_JOURNAL_TLS_KEY_FILE'], '/etc/sidecar/journal/tls.key')
        profile = operator['profiles']['noa-profile']
        for name in driver.WORKLOADS:
            self.assertEqual(profile[name + '.journal-secret'], 'noa-journal-' + name)
            self.assertEqual(profile[name + '.journal-writer-uri-san'], 'spiffe://noa.local/journal/' + name)
        self.assertNotIn('PRIVATE KEY', json.dumps(captured))

    def test_cluster_accepts_only_the_explicit_demo_profile(self):
        with patch.dict(driver.ENV, {'NOA_K8S_PROFILE': 'ioc-noa-01a1872c'}):
            self.assertEqual(driver.Cluster('ioc-noa-01a1872c').context, 'ioc-noa-01a1872c')
            for context in ('minikube', 'production', 'ioc-identity-01a18327', 'ioc-istio-qualification'):
                with self.assertRaises(ValueError):
                    driver.Cluster(context)
        with patch.dict(driver.ENV, {'NOA_K8S_PROFILE': 'production'}):
            with self.assertRaises(ValueError):
                driver.Cluster('production')

    def test_cleanup_uses_observed_hash_and_removes_mas_before_binding(self):
        b = {'metadata': {'name': 'binding'}, 'spec': {'profileName': 'noa-profile', 'workloadName': 'noa-schedule-agent',
             'configurationHash': 'observed-hash', 'masName': 'mas', 'masUID': 'uid'},
             'status': {'conditions': [{'type': 'DeAdopted', 'status': 'True'}]}}
        c = Mock()
        c.kubectl.side_effect = lambda *args: json.dumps({'items': [b]}) if 'mediationbindings' in args else 'exists'
        adoption.deactivate(c)
        calls = [call.args for call in c.kubectl.call_args_list]
        self.assertTrue(any('ioc.cisco.com/de-adopt=observed-hash' in args for args in calls))
        deletes = [args for args in calls if 'delete' in args]
        self.assertIn('multiagentsystem', deletes[0])
        self.assertIn('mediationbinding', deletes[1])
        self.assertFalse(any('finalizers' in str(args) or '--force' in args for args in calls))

    def test_retained_cr_uid_does_not_need_rebinding(self):
        b = {'metadata': {'name': 'binding'}, 'spec': {'profileName': 'noa-profile', 'workloadName': 'noa-schedule-agent', 'masName': 'mas', 'masUID': 'uid'}}
        c = Mock()
        c.kubectl.side_effect = lambda *args: json.dumps({'items': [b]}) if 'mediationbindings' in args else json.dumps({'metadata': {'uid': 'uid'}})
        self.assertFalse(adoption.needs_rebind(c, 'mas'))
        self.assertTrue(adoption.needs_rebind(c, 'other-mas'))


class HelmPreflightTest(unittest.TestCase):
    def test_repeated_up_does_not_submit_an_inconsistent_merge_of_operator_fields(self):
        desired = chart_values.values(env={'DEMO_ADAPTER': 'envoy'})
        objects = helm.documents(driver.command('helm', 'template', helm.RELEASE, helm.CHART,
            '--namespace', helm.NAMESPACE, '--values', '-', data=json.dumps(helm.release_values(desired))))
        deployment = next(obj for obj in objects if obj['kind'] == 'Deployment'
                          and obj['metadata']['name'] == 'noa-schedule-agent')
        live = deepcopy(deployment)
        live['metadata']['annotations'] = {'meta.helm.sh/release-name': helm.RELEASE,
                                          'meta.helm.sh/release-namespace': helm.NAMESPACE}
        live['metadata'].setdefault('labels', {})['app.kubernetes.io/managed-by'] = 'Helm'
        pod = live['spec']['template']['spec']
        pod.setdefault('volumes', []).append({'name': 'ioc-plugin', 'emptyDir': {}})
        pod['initContainers'] = [{'name': 'ioc-plugin', 'image': 'fixture/plugin:dev',
                                 'volumeMounts': [{'name': 'ioc-plugin', 'mountPath': '/plugin'}]}]
        def merge(target, patch):
            if not isinstance(patch, dict):
                return deepcopy(patch)
            result = deepcopy(target) if isinstance(target, dict) else {}
            for key, value in patch.items():
                if value is None:
                    result.pop(key, None)
                else:
                    result[key] = merge(result.get(key), value)
            return result
        def kubectl(*args, data=None):
            if 'get' in args:
                return json.dumps(live)
            if '--dry-run=server' in args and '--patch-file' in args:
                candidate = merge(live, json.loads(Path(args[args.index('--patch-file') + 1]).read_text()))
                pod = candidate['spec']['template']['spec']
                volumes = {volume['name'] for volume in pod.get('volumes', [])}
                for container in pod.get('initContainers', []) + pod['containers']:
                    for mount in container.get('volumeMounts', []):
                        if mount['name'] not in volumes:
                            raise RuntimeError('init container references nonexistent volume: ' + mount['name'])
            return ''
        cluster = Mock(context='ioc-istio-qualification', kubectl=Mock(side_effect=kubectl))
        command = Mock(return_value='v4.0.0')
        with patch.object(helm, 'render', return_value=('rendered', [deployment])), \
             patch.object(chart_values, 'values', return_value=desired):
            helm.install(cluster, command)
        self.assertTrue(any(call.args[:3] == ('helm', 'upgrade', '--install') for call in command.call_args_list))

    def test_install_resolves_once_and_uses_the_same_configuration_for_both_helm_calls(self):
        resolved = {'workloads': {}, 'fixture': 'one configuration'}
        observed = {}
        def command(*args, data=None):
            if args[:2] == ('helm', 'version'):
                return 'v4.0.0'
            if args[:2] == ('helm', 'template'):
                observed['rendered'] = json.loads(data)
                return ''
            if args[:3] == ('helm', 'upgrade', '--install'):
                observed['installed'] = json.loads(Path(args[args.index('-f') + 1]).read_text())
            return ''
        cluster = Mock(context='ioc-istio-qualification')
        with patch.object(chart_values, 'values', return_value=resolved) as values:
            helm.install(cluster, command)
        values.assert_called_once()
        self.assertEqual(observed['rendered'], observed['installed'])
        self.assertIsNone(observed['installed']['workloads']['noa-mcp'])
        cluster.kubectl.assert_not_called()

    def test_template_failure_precedes_any_resource_mutation(self):
        cluster = Mock(context='ioc-istio-qualification')
        with patch.object(chart_values, 'values', return_value={'workloads': {}}):
            with self.assertRaisesRegex(RuntimeError, 'invalid chart'):
                helm.install(cluster, Mock(side_effect=RuntimeError('invalid chart')))
        cluster.kubectl.assert_not_called()


class InitializationRetryTest(unittest.TestCase):
    def job(self, condition='Failed', **metadata):
        return {'apiVersion': 'batch/v1', 'kind': 'Job',
                'metadata': {'name': 'demo-postgres-init-0123456789', 'namespace': helm.NAMESPACE,
                             'uid': 'original-uid', 'resourceVersion': '12',
                             'labels': {'ioc.cisco.com/demo': 'noa-minikube', 'app.kubernetes.io/managed-by': 'Helm'},
                             'annotations': {'meta.helm.sh/release-name': helm.RELEASE,
                                             'meta.helm.sh/release-namespace': helm.NAMESPACE}, **metadata},
                'spec': {'activeDeadlineSeconds': 900},
                'status': {'conditions': [{'type': condition, 'status': 'True'}]}}

    def test_explicit_install_retries_failed_job_and_then_reuses_success(self):
        desired = self.job()
        state = {'job': desired}
        events = []

        class Cluster:
            context = 'ioc-istio-qualification'

            def kubectl(self, *args, data=None):
                events.append(('kubectl', args))
                if 'get' in args:
                    return json.dumps(state['job']) if state['job'] else ''
                if '--raw' in args:
                    options = json.loads(data)
                    self_case.assertEqual(options['preconditions'], {'uid': 'original-uid', 'resourceVersion': '12'})
                    self_case.assertEqual(options['propagationPolicy'], 'Foreground')
                    self_case.assertEqual(args[args.index('--raw') + 1],
                                          '/apis/batch/v1/namespaces/' + helm.NAMESPACE + '/jobs/' + desired['metadata']['name'])
                    state['job'] = None
                return ''

            def wait(self, *args):
                pass

        self_case = self
        cluster = Cluster()

        def command(*args, **kwargs):
            events.append(('command', args))
            if args[:2] == ('helm', 'version'):
                return 'v4.0.0'
            if args[:3] == ('helm', 'upgrade', '--install') and state['job'] is None:
                state['job'] = self.job('Complete', uid='replacement-uid', resourceVersion='20')
            return ''

        with patch.object(helm, 'render', return_value=('rendered', [desired])), \
             patch.object(chart_values, 'values', return_value={'workloads': {}}):
            helm.install(cluster, command)
            driver.cf_platform.initialize(cluster, [desired])
            helm.install(cluster, command)
            driver.cf_platform.initialize(cluster, [desired])
        deletions = [i for i, event in enumerate(events) if '--raw' in event[1]]
        self.assertEqual(len(deletions), 1)
        upgrade = next(i for i, event in enumerate(events) if event[1][:3] == ('helm', 'upgrade', '--install'))
        self.assertLess(deletions[0], upgrade)
        self.assertEqual(state['job']['metadata']['uid'], 'replacement-uid')

    def test_retry_rejects_failed_jobs_without_exact_existing_ownership(self):
        desired = self.job()
        cases = {
            'release': {'annotations': {'meta.helm.sh/release-name': 'other', 'meta.helm.sh/release-namespace': helm.NAMESPACE}},
            'release namespace': {'annotations': {'meta.helm.sh/release-name': helm.RELEASE, 'meta.helm.sh/release-namespace': 'other'}},
            'unowned': {'annotations': {}},
            'demo label': {'labels': {'ioc.cisco.com/demo': 'other', 'app.kubernetes.io/managed-by': 'Helm'}},
            'manager': {'labels': {'ioc.cisco.com/demo': 'noa-minikube', 'app.kubernetes.io/managed-by': 'other'}},
            'namespace': {'namespace': 'other'},
            'replacement name': {'name': 'another-job'},
            'missing UID': {'uid': ''},
            'missing version': {'resourceVersion': ''},
        }
        for reason, metadata in cases.items():
            with self.subTest(reason=reason):
                cluster = Mock(kubectl=Mock(return_value=json.dumps(self.job(**metadata))))
                with self.assertRaisesRegex(ValueError, 'without this demo release ownership'):
                    helm.retry_failed_initializers(cluster, [desired])
                self.assertFalse(any('delete' in call.args for call in cluster.kubectl.call_args_list))

    def test_retry_preserves_absent_running_successful_and_unselected_jobs(self):
        desired = self.job()
        for live in ('', json.dumps(self.job('Complete')), json.dumps(self.job('Suspended'))):
            with self.subTest(live=live):
                cluster = Mock(kubectl=Mock(return_value=live))
                helm.retry_failed_initializers(cluster, [desired])
                self.assertFalse(any('delete' in call.args for call in cluster.kubectl.call_args_list))
        cluster = Mock()
        helm.retry_failed_initializers(cluster, [self.job(name='unrelated-job')])
        cluster.kubectl.assert_not_called()
        with self.assertRaisesRegex(ValueError, 'namespace boundary'):
            helm.retry_failed_initializers(cluster, [self.job(namespace='other')])
        cluster.kubectl.assert_not_called()

    def test_delete_precondition_conflict_stops_before_upgrade(self):
        desired = self.job()
        def kubectl(*args, **kwargs):
            if '--raw' in args:
                raise RuntimeError('UID/resourceVersion precondition conflict')
            return json.dumps(desired)
        cluster = Mock(kubectl=Mock(side_effect=kubectl))
        command = Mock()
        with patch.object(helm, 'render', return_value=('rendered', [desired])):
            with self.assertRaisesRegex(RuntimeError, 'precondition conflict'):
                helm.install(cluster, command)
        command.assert_not_called()
        self.assertFalse(any('patch' in call.args and '--dry-run=server' not in call.args for call in cluster.kubectl.call_args_list))


class DemoResourceOwnershipTest(unittest.TestCase):
    def resource(self, **metadata):
        return {'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {
            'name': 'demo-state', 'namespace': helm.NAMESPACE, 'uid': 'observed', 'resourceVersion': '7', **metadata}}

    def test_unmarked_name_collision_is_rejected_without_mutation(self):
        desired = {'apiVersion': 'v1', 'kind': 'ConfigMap',
                   'metadata': {'name': 'demo-state', 'namespace': helm.NAMESPACE}}
        cluster = Mock(kubectl=Mock(return_value=json.dumps({'metadata': {
            'name': 'demo-state', 'namespace': helm.NAMESPACE, 'uid': 'manual', 'resourceVersion': '1'}})))
        with self.assertRaisesRegex(ValueError, 'ownership|unmarked|unrelated'):
            helm.legacy_adoptions(cluster, [desired])
        self.assertFalse(any('patch' in call.args for call in cluster.kubectl.call_args_list))

    def test_only_positive_release_ownership_or_labeled_legacy_resources_are_accepted(self):
        own = {'meta.helm.sh/release-name': helm.RELEASE, 'meta.helm.sh/release-namespace': helm.NAMESPACE}
        for metadata, expected in (
            ({'annotations': own, 'labels': {'app.kubernetes.io/managed-by': 'Helm'}}, 0),
            ({'labels': {'ioc.cisco.com/demo': 'noa-minikube'}}, 1),
            ({'annotations': own}, None),
            ({'labels': {'app.kubernetes.io/managed-by': 'Helm'}}, None),
            ({'labels': {'ioc.cisco.com/demo': 'other'}}, None),
            ({'labels': {'ioc.cisco.com/demo': 'noa-minikube', 'app.kubernetes.io/managed-by': 'other'}}, None),
            ({'annotations': {**own, 'meta.helm.sh/release-name': 'other'}, 'labels': {'ioc.cisco.com/demo': 'noa-minikube'}}, None),
            ({'annotations': {**own, 'meta.helm.sh/release-namespace': 'other'}, 'labels': {'ioc.cisco.com/demo': 'noa-minikube'}}, None),
        ):
            with self.subTest(metadata=metadata):
                cluster = Mock(kubectl=Mock(return_value=json.dumps(self.resource(**metadata))))
                if expected is None:
                    with self.assertRaises(ValueError):
                        helm.legacy_adoptions(cluster, [self.resource()])
                else:
                    plan = helm.legacy_adoptions(cluster, [self.resource()])
                    self.assertEqual(len(plan), expected)
                    cluster.kubectl.assert_called_once()
                    helm.adopt_legacy_resources(cluster, plan)
                    if expected:
                        patch_data = json.loads(cluster.kubectl.call_args.args[-1])
                        self.assertEqual(patch_data['metadata']['uid'], 'observed')
                        self.assertEqual(patch_data['metadata']['resourceVersion'], '7')
                    else:
                        cluster.kubectl.assert_called_once()

    def test_collision_late_in_release_stops_before_adoption_or_failed_job_retry(self):
        first = self.resource(labels={'ioc.cisco.com/demo': 'noa-minikube'})
        collision = self.resource(name='unmarked')
        cluster = Mock(context='ioc-istio-qualification')
        cluster.kubectl.side_effect = [json.dumps(first), json.dumps(collision)]
        with patch.object(helm, 'render', return_value=('', [first, collision])), \
             patch.object(chart_values, 'values', return_value={'workloads': {}}), \
             patch.object(helm, 'retry_failed_initializers') as retry:
            with self.assertRaisesRegex(ValueError, 'ownership'):
                helm.install(cluster, Mock())
        retry.assert_not_called()
        self.assertTrue(all('get' in call.args for call in cluster.kubectl.call_args_list))


class OperatorCRDOwnershipTest(unittest.TestCase):
    def test_create_binding_crd_only_when_absent_or_owned_by_this_release(self):
        for annotations, expected in (
                (None, True), ({}, False),
                ({'meta.helm.sh/release-name': 'other', 'meta.helm.sh/release-namespace': helm.OPERATOR_NAMESPACE}, False),
                ({'meta.helm.sh/release-name': 'noa', 'meta.helm.sh/release-namespace': helm.OPERATOR_NAMESPACE}, True)):
            with self.subTest(annotations=annotations):
                raw = '' if annotations is None else json.dumps({'metadata': {'annotations': annotations}})
                self.assertEqual(helm.operator_crd_create(Mock(kubectl=Mock(return_value=raw))), expected)


class IstioOwnershipTest(unittest.TestCase):
    def run_install(self, annotations):
        desired = {'apiVersion': 'v1', 'kind': 'ServiceAccount',
                   'metadata': {'name': 'istiod-noa', 'namespace': 'istio-system'}}
        live = desired | {'metadata': desired['metadata'] | {'annotations': annotations,
                           'labels': {'app.kubernetes.io/managed-by': 'Helm'}}}
        class Cluster:
            context = 'ioc-istio-qualification'
            def kubectl(self, *args, **kwargs):
                if args[0] == 'get' and args[1] == 'crd':
                    return 'existing-crd'
                if args[0] == 'create':
                    return json.dumps(desired)
                if 'patch' in args:
                    raise AssertionError('must not re-adopt a Helm-owned object')
                return json.dumps(live)
        commands = []
        def command(*args, **kwargs):
            commands.append(args)
            if args[:2] == ('helm', 'version'):
                return 'v4.0.0'
            return ''
        helm.install_istio(Cluster(), command)
        return commands

    def test_rerun_accepts_only_the_existing_istio_release_and_namespace(self):
        for release, namespace in (('istio-noa', 'istio-system'), ('other', 'istio-system'), ('istio-noa', 'other')):
            annotations = {'meta.helm.sh/release-name': release, 'meta.helm.sh/release-namespace': namespace}
            with self.subTest(release=release, namespace=namespace):
                if (release, namespace) == ('istio-noa', 'istio-system'):
                    commands = self.run_install(annotations)
                    self.assertTrue(any(args[:4] == ('helm', 'upgrade', '--install', 'istio-noa') for args in commands))
                else:
                    with self.assertRaises(ValueError):
                        self.run_install(annotations)


class OnboardingTest(unittest.TestCase):
    def test_manual_platform_has_no_mas_and_no_running_ce_or_app(self):
        for adapter in ('envoy', 'shadi'):
            values = chart_values.values(env={'DEMO_ADAPTER': adapter, 'DEMO_BOOTSTRAP': 'no'})
            self.assertEqual(values['mas']['id'], '')
            for name, workload in values['workloads'].items():
                if name.startswith('noa') or name in ('envoy', 'enforcement-shadi-verifier', 'ioc-scale-cf-demo-ce'):
                    self.assertEqual(workload['replicas'], 0, name)
            self.assertNotIn('ioc-scale-cfn-svc', values['workloads'])

    def test_manual_attach_activates_apps_and_matches_timeout(self):
        values = chart_values.values(mas_id='d46ca93a-7f46-4264-92bb-f97eb3c22e8f', env={'DEMO_ADAPTER': 'shadi', 'DEMO_BOOTSTRAP': 'no', 'CF_ENFORCEMENT_TIMEOUT': '3s'})
        self.assertNotEqual(values['workloads']['ioc-scale-cf-demo-ce'].get('replicas'), 0)
        env = {e['name']: e for e in values['workloads']['noa-moderator']['podSpec']['containers'][0]['env']}
        self.assertEqual(env['NOA_DECISION_TIMEOUT']['value'], '3s')

    def test_resolve_requires_explicit_selection_and_known_uuid(self):
        one = {'id': 'd46ca93a-7f46-4264-92bb-f97eb3c22e8f', 'cognition_engines': ['ce']}
        two = {'id': 'e46ca93a-7f46-4264-92bb-f97eb3c22e8f'}
        api = Mock()
        api.call.side_effect = lambda path: {'workspaces': [{'id': 'w'}]} if path == '/api/workspaces' else {'systems': [one, two]}
        with self.assertRaisesRegex(ValueError, 'lists 2 MAS'):
            onboarding.resolve(api)
        with self.assertRaisesRegex(ValueError, 'not in the management'):
            onboarding.resolve(api, 'f46ca93a-7f46-4264-92bb-f97eb3c22e8f')
        self.assertEqual(onboarding.resolve(api, one['id']), one['id'])

    def test_changed_mas_restarts_gateway_subpath_configuration(self):
        first = chart_values.values(mas_id='first', env={'DEMO_ADAPTER': 'envoy'})
        second = chart_values.values(mas_id='second', env={'DEMO_ADAPTER': 'envoy'})
        for name in ('envoy',):
            self.assertNotEqual(first['workloads'][name]['podAnnotations'], second['workloads'][name]['podAnnotations'])

    def test_configure_waits_owned_jobs_without_exec_schema_repairs_or_blanket_restarts(self):
        cluster = Mock()
        with patch.object(driver, 'ADAPTER', 'shadi'), patch.object(driver, 'ENV', {'DEMO_BOOTSTRAP': 'no'}), \
             patch.object(driver, 'infrastructure', return_value=[{'kind': 'Job'}]) as rendered, \
             patch.object(driver.cf_platform, 'initialize') as initialize, patch.object(onboarding, 'bind'):
            driver.configure(cluster, Path('/tmp/unused'), {'postgres': 'postgres:17-alpine'})
        initialize.assert_called_once_with(cluster, [{'kind': 'Job'}])
        self.assertFalse(any('exec' in call.args or 'restart' in call.args for call in cluster.kubectl.call_args_list))

    def test_manual_forward_skips_stopped_ui_and_keeps_platform_forward(self):
        from unittest.mock import patch
        spec = importlib.util.spec_from_file_location('noa_minikube_serve_test', ROOT / 'demos/mini-kube/noa/runtime/run.py')
        driver = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(driver)
        cluster = Mock(context='ioc-istio-qualification')
        cluster.kubectl.side_effect = lambda *args: json.dumps({'subsets': [] if 'noa-ui' in args else [{'addresses': [{'ip': '127.0.0.1'}]}]})
        process = Mock()
        process.poll.return_value = None
        with patch.object(driver.subprocess, 'Popen', return_value=process) as popen, patch.object(driver.time, 'sleep', side_effect=KeyboardInterrupt):
            with self.assertRaises(KeyboardInterrupt):
                driver.serve(cluster)
        services = [call.args[0] for call in popen.call_args_list]
        self.assertEqual(len(services), 4)
        self.assertFalse(any('service/noa-ui' in command for command in services))
        self.assertTrue(any('service/ioc-scale-cf-mgmt-plane-ui' in command for command in services))

    def test_legacy_demo_name_migration_preserves_uuid_and_agent_ownership(self):
        api = Mock()
        wanted = onboarding.config()
        legacy = {'id': 'retained-id', 'name': 'ioc-noa-kubernetes-demo', 'agents': wanted['agents']}
        api.call.return_value = {'systems': [legacy]}
        onboarding.migrate_legacy_mas(api, 'workspace', wanted)
        api.call.assert_called_with('/api/workspaces/workspace/multi-agentic-systems/retained-id', 'PUT', {'name': wanted['mas_name'], 'description': wanted['mas_description']})

    def test_ce_association_uses_workspace_cfn_after_node_name_migration(self):
        api = Mock()
        wanted = onboarding.config()
        engines = [{'id': 'old', 'ce_type': wanted['ce_type'], 'enforcing_url': wanted['ce_address'], 'cfn_id': 'old-node', 'status': 'online'},
                   {'id': 'current', 'ce_type': wanted['ce_type'], 'enforcing_url': wanted['ce_address'], 'cfn_id': 'new-node', 'status': 'online'}]
        def call(path, *args, **kwargs):
            if path == '/api/workspaces': return {'workspaces': [{'id': 'w', 'cfn_id': 'new-node'}]}
            if path == '/api/cognition-engines': return {'cognition_engines': engines}
        api.call.side_effect = call
        onboarding.bootstrap.associate_ce(api, 'w', 'mas', wanted)
        api.call.assert_called_with('/api/workspaces/w/multi-agentic-systems/mas/cognition-engines', 'POST', {'ce_id': 'current'}, accept=(409,))

    def test_platform_restart_retains_mas_uid_input_but_stops_ce_for_manual_mode(self):
        values = chart_values.values(mas_id='retained', activate=False, env={'DEMO_ADAPTER': 'envoy', 'DEMO_BOOTSTRAP': 'no'})
        self.assertEqual(values['mas']['id'], 'retained')
        self.assertEqual(values['workloads']['noa']['replicas'], 0)
        self.assertEqual(values['workloads']['ioc-scale-cf-demo-ce']['replicas'], 0)


class MinikubeImagePreparationTest(unittest.TestCase):
    def test_refresh_preserves_immutable_images_for_init_containers(self):
        saved = dict(driver.IMAGE_SOURCES)
        for key in driver.LOCAL_IMAGES:
            saved[key] = 'localhost:5000/' + key + '@sha256:' + 'a'*64
        live = [{'kind': 'Deployment', 'metadata': {'name': 'envoy'},
                 'spec': {'template': {'spec': {'containers': [{'image': saved['envoy']}]}}}}]
        for name in ('noa', 'noa-schedule-agent', 'noa-itinerary-agent'):
            live.append({'kind': 'Deployment', 'metadata': {'name': name},
                         'spec': {'template': {'spec': {'containers': [{'image': saved['noa']}]}}}})
        desired = deepcopy(live)
        for workload in live[1:]:
            workload['spec']['template']['spec']['containers'][0]['image'] = 'example/noa@sha256:' + 'b'*64
        cluster = Mock()
        def kubectl(*args):
            if 'deployments' in args:
                return json.dumps({'items': live})
            if 'demo-images' in args:
                return json.dumps({'data': saved})
            return json.dumps({'data': {'mas-id': 'retained-mas'}})
        cluster.kubectl.side_effect = kubectl
        with patch.object(driver, 'infrastructure', return_value=desired), \
             patch.object(driver.helm_deploy, 'install') as install:
            driver.refresh(cluster)
        images = install.call_args.args[2]
        for key in driver.LOCAL_IMAGES:
            self.assertEqual(images[key], saved[key], key)
        self.assertEqual(images['noa'], 'example/noa@sha256:' + 'b'*64)

    def test_shadi_migration_pulls_selected_operator(self):
        with patch.object(driver, 'ADAPTER', 'shadi'), patch.object(driver, 'IMAGE_MODE', 'pull'), \
             patch.object(driver, 'command', return_value='') as command:
            driver.prepare_migration_operator(Path('/tmp/unused'))
        command.assert_called_once_with('docker', 'pull', driver.IMAGE_SOURCES['operator'])

    def test_up_prepares_migration_operator_only_for_existing_envoy_installation(self):
        for existing in ('', '{"spec":{"template":{"spec":{"containers":[{"name":"operator"}]}}}}'):
            cluster = Mock(context='ioc-istio-qualification')
            cluster.kubectl.return_value = existing
            with self.subTest(existing=bool(existing)), patch.object(driver, 'ADAPTER', 'shadi'), \
                 patch.object(driver, 'prepare_migration_operator') as prepare, \
                 patch.object(driver, 'command', return_value=''), \
                 patch.object(driver, 'registry', side_effect=RuntimeError('stop before deployment')):
                with self.assertRaisesRegex(RuntimeError, 'stop before deployment'):
                    driver.up(cluster, Path('/tmp/unused'))
                self.assertEqual(prepare.call_count, bool(existing))

    def test_local_shadi_wrapper_targets_published_mas_architecture(self):
        sources = driver.IMAGE_SOURCES | {'shadi-mas': 'ioc-noa-mas-shadi:dev'}
        with patch.object(driver, 'ADAPTER', 'shadi'), patch.object(driver, 'IMAGE_SOURCES', sources), \
             patch.object(driver, 'build_binaries'), patch.object(driver, 'build_apps'), \
             patch.object(driver.shutil, 'copy2'), patch.object(driver, 'command', return_value='') as command:
            driver.build_local(Path('/tmp/unused'))
        wrapper = next(call.args for call in command.call_args_list if 'ioc-noa-mas-shadi:dev' in call.args)
        self.assertIn('--platform', wrapper)
        self.assertEqual(wrapper[wrapper.index('--platform') + 1], 'linux/amd64')
        self.assertIn('--pull', wrapper)

    def test_pull_with_build_false_acquires_only_selected_enforcement_images(self):
        for adapter, selected in (
                ('envoy', ('plugin', 'wasm', 'operator')),
                ('shadi', ('shadi-verifier', 'shadi-host', 'slim-mcp-host'))):
            with self.subTest(adapter=adapter), patch.object(driver, 'IMAGE_MODE', 'pull'), \
                 patch.object(driver, 'ADAPTER', adapter), patch.object(driver, 'ENV', {'DEMO_BUILD': 'false'}), \
                 patch.object(driver, 'command', return_value='') as command:
                driver.prepare_images(Path('/tmp/unused'))
                calls = [call.args for call in command.call_args_list]
                self.assertEqual({call[2] for call in calls}, {driver.IMAGE_SOURCES[key] for key in
                    ('mediation-core', 'explorer', 'mcp-guard', *selected)})
                self.assertTrue(all(call[:2] == ('docker', 'pull') for call in calls))

    def test_failed_pull_stops_before_helpers_build_or_cluster_changes(self):
        calls = []
        def command(*args, **kwargs):
            calls.append(args)
            raise RuntimeError('registry unavailable')
        with patch.object(driver, 'IMAGE_MODE', 'pull', create=True), patch.object(driver, 'ADAPTER', 'envoy'), \
             patch.object(driver, 'ENV', {'DEMO_BUILD': 'true'}), patch.object(driver, 'command', command):
            with self.assertRaisesRegex(RuntimeError, 'registry unavailable'):
                driver.prepare_images(Path('/tmp/unused'))
        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0][:2], ('docker', 'pull'))


if __name__ == "__main__":
    unittest.main()
