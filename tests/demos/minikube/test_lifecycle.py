"""NOA onboarding, Helm ownership, cleanup and image preparation."""
import importlib.util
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
            self.assertNotEqual(values['workloads']['ioc-scale-cfn-svc'].get('replicas'), 0)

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

    def test_changed_mas_restarts_gateway_and_ce_subpath_configuration(self):
        first = chart_values.values(mas_id='first', env={'DEMO_ADAPTER': 'envoy'})
        second = chart_values.values(mas_id='second', env={'DEMO_ADAPTER': 'envoy'})
        for name in ('envoy', 'ioc-scale-cf-demo-ce'):
            self.assertNotEqual(first['workloads'][name]['podAnnotations'], second['workloads'][name]['podAnnotations'])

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
