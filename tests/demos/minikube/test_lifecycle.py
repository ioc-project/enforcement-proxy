# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""NOA onboarding, Helm ownership, cleanup and image preparation."""
import importlib.util
from copy import deepcopy
import json
from pathlib import Path
import unittest
import sys
import tempfile
from unittest.mock import Mock, patch

import yaml


ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / 'qualification/mini-kube/noa/runtime'))
spec = importlib.util.spec_from_file_location('noa_helm_ownership', ROOT / 'qualification/mini-kube/noa/runtime/helm_deploy.py')
helm = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helm)
import chart_values
import onboarding
SPEC = importlib.util.spec_from_file_location('minikube_image_driver', ROOT / 'qualification/mini-kube/noa/runtime/run.py')
driver = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(driver)


class AdoptionTest(unittest.TestCase):

    def test_cluster_accepts_only_the_explicit_demo_profile(self):
        with patch.dict(driver.ENV, {'NOA_K8S_PROFILE': 'ioc-noa-01a1872c'}):
            self.assertEqual(driver.Cluster('ioc-noa-01a1872c').context, 'ioc-noa-01a1872c')
            for context in ('minikube', 'production', 'ioc-identity-01a18327', 'ioc-istio-qualification'):
                with self.assertRaises(ValueError):
                    driver.Cluster(context)
        with patch.dict(driver.ENV, {'NOA_K8S_PROFILE': 'production'}):
            with self.assertRaises(ValueError):
                driver.Cluster('production')




class HelmPreflightTest(unittest.TestCase):
    def test_repeated_up_does_not_submit_an_inconsistent_merge_of_operator_fields(self):
        desired = chart_values.values(env={'DEMO_ADAPTER': 'envoy'})
        objects = helm.documents(driver.command('helm', 'template', helm.RELEASE, helm.CHART,
            '--namespace', helm.NAMESPACE, '--values', '-', data=json.dumps(helm.release_values(desired))))
        deployment = next(obj for obj in objects if obj['kind'] == 'Deployment'
                          and obj['metadata']['name'] == 'ioc-noa-schedule-agent')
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
        with tempfile.TemporaryDirectory() as directory, \
             patch.object(helm.cli_runtime, 'DEMO', Path(directory)), \
             patch.object(helm.cli_runtime.demo_cli, 'invoke', return_value={'phase': 'Applied'}) as invoke, \
             patch.object(helm, 'render', return_value=('rendered', [deployment])), \
             patch.object(chart_values, 'values', return_value=desired), \
             patch.object(helm, 'discover_api_server_egress', return_value=[{'cidr': '172.17.0.2/32', 'port': 8443}]):
            helm.install(cluster, command)
            config, action = invoke.call_args.args
            self.assertEqual(action, 'apply-platform')
            self.assertFalse(yaml.safe_load(config.read_text())['platform']['server_side'])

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
        def invoke(path, action):
            self.assertEqual(action, 'apply-platform')
            config = yaml.safe_load(path.read_text())
            observed['installed'] = json.loads(Path(config['platform']['values_files'][0]).read_text())
            return {'phase': 'Applied'}
        with tempfile.TemporaryDirectory() as directory, \
             patch.object(helm.cli_runtime, 'DEMO', Path(directory)), \
             patch.object(helm.cli_runtime.demo_cli, 'invoke', side_effect=invoke), \
             patch.object(chart_values, 'values', return_value=resolved) as values:
            helm.install(cluster, command)
        values.assert_called_once()
        self.assertEqual(observed['rendered'], observed['installed'])
        self.assertEqual(observed['installed']['workloads'], {})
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
                'metadata': {'name': 'ioc-db-init-0123456789', 'namespace': helm.NAMESPACE,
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

        def invoke(path, action):
            self.assertEqual(action, 'apply-platform')
            events.append(('cli', (action,)))
            if state['job'] is None:
                state['job'] = self.job('Complete', uid='replacement-uid', resourceVersion='20')
            return {'phase': 'Applied'}
        with tempfile.TemporaryDirectory() as directory, \
             patch.object(helm.cli_runtime, 'DEMO', Path(directory)), \
             patch.object(helm.cli_runtime.demo_cli, 'invoke', side_effect=invoke), \
             patch.object(helm, 'render', return_value=('rendered', [desired])), \
             patch.object(chart_values, 'values', return_value={'workloads': {}}):
            helm.install(cluster, command)
            driver.cf_platform.initialize(cluster, [desired])
            helm.install(cluster, command)
            driver.cf_platform.initialize(cluster, [desired])
        deletions = [i for i, event in enumerate(events) if '--raw' in event[1]]
        self.assertEqual(len(deletions), 1)
        upgrade = next(i for i, event in enumerate(events) if event == ('cli', ('apply-platform',)))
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
        with patch.object(helm, 'render', return_value=('rendered', [desired])), \
             patch.object(helm, 'discover_api_server_egress', return_value=[{'cidr': '172.17.0.2/32', 'port': 8443}]):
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
            helm.check_ownership(cluster, [desired])
        self.assertFalse(any('patch' in call.args for call in cluster.kubectl.call_args_list))

    def test_only_exact_release_ownership_is_accepted(self):
        own = {'meta.helm.sh/release-name': helm.RELEASE, 'meta.helm.sh/release-namespace': helm.NAMESPACE}
        for metadata, accepted in (
            ({'annotations': own, 'labels': {'app.kubernetes.io/managed-by': 'Helm'}}, True),
            ({'labels': {'ioc.cisco.com/demo': 'noa-minikube'}}, False),
            ({'annotations': own}, False),
            ({'labels': {'app.kubernetes.io/managed-by': 'Helm'}}, False),
            ({'annotations': {**own,'meta.helm.sh/release-name':'other'},'labels':{'app.kubernetes.io/managed-by':'Helm'}},False),
            ({'annotations': {**own,'meta.helm.sh/release-namespace':'other'},'labels':{'app.kubernetes.io/managed-by':'Helm'}},False),
        ):
            with self.subTest(metadata=metadata):
                cluster = Mock(kubectl=Mock(return_value=json.dumps(self.resource(**metadata))))
                if accepted:
                    helm.check_ownership(cluster, [self.resource()])
                else:
                    with self.assertRaises(ValueError):
                        helm.check_ownership(cluster, [self.resource()])
                cluster.kubectl.assert_called_once()
                self.assertFalse(any('patch' in call.args for call in cluster.kubectl.call_args_list))

    def test_collision_late_in_release_stops_before_adoption_or_failed_job_retry(self):
        first = self.resource(labels={'ioc.cisco.com/demo': 'noa-minikube', 'app.kubernetes.io/managed-by': 'Helm'}, annotations={'meta.helm.sh/release-name':helm.RELEASE,'meta.helm.sh/release-namespace':helm.NAMESPACE})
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


class IstioChartSourceTest(unittest.TestCase):
    def test_default_uses_pinned_oci_charts_and_pulls_pilot_before_rendering(self):
        with patch.dict('os.environ', DEMO_ISTIO_CHARTS=''):
            charts = helm.istio_charts.sources()
        command = Mock()
        for name in ('base', 'istiod', 'cni'):
            self.assertEqual(charts[name], f'oci://gcr.io/istio-release/charts/{name}:{helm.ISTIO_VERSION}')
        archive = helm.istio_charts.pilot(charts['istiod'], command, '/tmp/charts')
        command.assert_called_once_with('helm', 'pull', charts['istiod'], '--destination', '/tmp/charts')
        self.assertEqual(archive.name, f'istiod-{helm.ISTIO_VERSION}.tgz')

    def test_local_release_requires_all_three_matching_charts_before_use(self):
        with tempfile.TemporaryDirectory() as tmp, patch.dict('os.environ', DEMO_ISTIO_CHARTS=tmp):
            with self.assertRaisesRegex(ValueError, 'Cannot read Istio base'):
                helm.istio_charts.sources()
            for name, folder in helm.istio_charts.DIRECTORIES.items():
                chart = Path(tmp) / folder / 'Chart.yaml'
                chart.parent.mkdir(parents=True)
                chart.write_text(yaml.safe_dump(dict(name=name, version=helm.ISTIO_VERSION,
                                                     appVersion=helm.ISTIO_VERSION)))
            charts = helm.istio_charts.sources()
            command = Mock()
            self.assertEqual(helm.istio_charts.pilot(charts['istiod'], command, tmp),
                             Path(tmp).resolve() / 'istio-control/istio-discovery')
            command.assert_not_called()
            for field in ('name', 'version', 'appVersion'):
                chart = charts['cni'] / 'Chart.yaml'
                original = chart.read_text()
                chart.write_text(yaml.safe_dump(yaml.safe_load(original) | {field: 'wrong'}))
                with self.assertRaisesRegex(ValueError, 'Expected Istio cni'):
                    helm.istio_charts.sources()
                chart.write_text(original)


class IstioOwnershipTest(unittest.TestCase):
    def run_install(self, annotations, captured_values=None):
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
            if captured_values is not None and '-f' in args:
                captured_values.append((args[:2], json.loads(Path(args[args.index('-f') + 1]).read_text())))
            if args[:2] == ('helm', 'version'):
                return 'v4.0.0'
            return ''
        helm.install_istio(Cluster(), command)
        return commands

    def test_render_and_install_disable_upstream_100_continue_in_istiod(self):
        captured_values = []
        self.run_install({'meta.helm.sh/release-name': 'istio-noa',
                          'meta.helm.sh/release-namespace': 'istio-system'}, captured_values)
        self.assertEqual([action for action, _ in captured_values],
                         [('helm', 'template'), ('helm', 'upgrade')])
        for action, values in captured_values:
            with self.subTest(action=action):
                self.assertEqual(values.get('env', {}).get('ENABLE_100_CONTINUE_HEADERS'), 'false')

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
        for adapter in ('envoy',):
            values = chart_values.values(env={'DEMO_ADAPTER': adapter, 'DEMO_BOOTSTRAP': 'no'})
            self.assertEqual(values['mas']['id'], '')
            for name, workload in values['workloads'].items():
                if name.startswith('noa') or name == 'ioc-scale-cf-demo-ce':
                    self.assertEqual(workload['replicas'], 0, name)
            self.assertNotIn('ioc-scale-cfn-svc', values['workloads'])


    def test_attach_requires_complete_identity_artifact_before_any_registry_read(self):
        cluster = Mock()
        with patch.object(driver, 'ENV', {}):
            with self.assertRaisesRegex(ValueError, 'ADAPTER_IDENTITY_CONFIG'):
                driver.lifecycle(cluster, 'attach')
        cluster.forward.assert_not_called()
        cluster.kubectl.assert_not_called()

    def test_changed_mas_rolls_declared_application_configuration(self):
        first = chart_values.values(mas_id='first', env={'DEMO_ADAPTER': 'envoy'})
        second = chart_values.values(mas_id='second', env={'DEMO_ADAPTER': 'envoy'})
        for name in ('noa', 'noa-schedule-agent', 'noa-mcp'):
            self.assertNotEqual(first['workloads'][name]['podAnnotations'], second['workloads'][name]['podAnnotations'])

    def test_configure_waits_owned_jobs_without_exec_schema_repairs_or_blanket_restarts(self):
        cluster = Mock()
        with patch.object(driver, 'ADAPTER', 'envoy'), patch.object(driver, 'ENV', {'DEMO_BOOTSTRAP': 'no'}), \
             patch.object(driver, 'infrastructure', return_value=[{'kind': 'Job'}]) as rendered, \
             patch.object(driver.cf_platform, 'initialize') as initialize, patch.object(onboarding, 'bind'), \
             patch.object(driver, 'ensure_release_bundle') as qualify:
            driver.configure(cluster, Path('/tmp/unused'), {'postgres': 'postgres:17-alpine'})
        qualify.assert_called_once_with(cluster, {'postgres': 'postgres:17-alpine'})
        initialize.assert_called_once_with(cluster, [{'kind': 'Job'}])
        self.assertFalse(any('exec' in call.args or 'restart' in call.args for call in cluster.kubectl.call_args_list))

    def test_manual_forward_skips_stopped_ui_and_keeps_platform_forward(self):
        from unittest.mock import patch
        spec = importlib.util.spec_from_file_location('noa_minikube_serve_test', ROOT / 'qualification/mini-kube/noa/runtime/run.py')
        driver = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(driver)
        cluster = Mock(context='ioc-istio-qualification')
        cluster.kubectl.side_effect = lambda *args: json.dumps({'subsets': [] if 'ioc-noa-ui' in args else [{'addresses': [{'ip': '127.0.0.1'}]}]})
        process = Mock()
        process.poll.return_value = None
        with patch.object(driver.subprocess, 'Popen', return_value=process) as popen, patch.object(driver.time, 'sleep', side_effect=KeyboardInterrupt):
            with self.assertRaises(KeyboardInterrupt):
                driver.serve(cluster)
        services = [call.args[0] for call in popen.call_args_list]
        self.assertEqual(len(services), 2)
        self.assertFalse(any('service/ioc-noa-ui' in command for command in services))
        self.assertTrue(any('service/ioc-cf-mgmt-plane-ui' in command for command in services))



    def test_platform_restart_retains_mas_uid_input_but_stops_ce_for_manual_mode(self):
        values = chart_values.values(mas_id='retained', activate=False, env={'DEMO_ADAPTER': 'envoy', 'DEMO_BOOTSTRAP': 'no'})
        self.assertEqual(values['mas']['id'], 'retained')
        self.assertEqual(values['workloads']['noa']['replicas'], 0)
        self.assertEqual(values['workloads']['ioc-scale-cf-demo-ce']['replicas'], 0)


class MinikubeImagePreparationTest(unittest.TestCase):
    def test_example_mas_builds_all_selected_adapters_without_token(self):
        from tests.demos.test_example_mas_k8s_lifecycle import native_modules
        with native_modules() as example:
            images = example.image_manager
            for adapter, count in (("envoy", 7), ("openshell", 3)):
                with self.subTest(adapter=adapter):
                    refs = {key: "local/" + key + ":test"
                            for key in (*images.native_keys(adapter), "example-mas")}
                    with patch.object(images, "command", return_value="") as command:
                        images.prepare(refs, {"DEMO_ADAPTER": adapter, "DEMO_IMAGES": "local"})
                    builds = [call.args for call in command.call_args_list]
                    self.assertEqual(len(builds), count)
                    self.assertEqual({args[args.index("-t") + 1] for args in builds}, set(refs.values()))
                    if adapter in ("envoy",):
                        self.assertTrue(any(ROOT / 'deployments/docker/Dockerfile.ioc-node-guard' in args for args in builds))
                    for args in builds:
                        self.assertEqual(args[:2], ("docker", "build"))
                        self.assertNotIn("--secret", args)
                    operator = next(args for args in builds if refs["operator"] in args)
                    self.assertEqual(operator[operator.index("--target") + 1], "runtime")

    def test_refresh_preserves_immutable_images_for_init_containers(self):
        saved = dict(driver.IMAGE_SOURCES)
        for key in driver.LOCAL_IMAGES:
            saved[key] = 'localhost:5000/' + key + '@sha256:' + 'a'*64
        live = [{'kind': 'Deployment', 'metadata': {'name': 'noa-mcp'},
                 'spec': {'template': {'spec': {'containers': [{'image': saved['noa']}]}}}}]
        for name in ('noa', 'noa-schedule-agent', 'noa-itinerary-agent'):
            live.append({'kind': 'Deployment', 'metadata': {'name': name},
                         'spec': {'template': {'spec': {'containers': [{'image': saved['noa']}]}}}})
        desired = deepcopy(live)
        for workload in live:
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
             patch.object(__import__('identity'),'config',return_value={'mas_id':'retained-mas','workloads':[]}), \
             patch.object(driver, 'activate') as install:
            driver.refresh(cluster)
        images = install.call_args.args[1]
        for key in driver.LOCAL_IMAGES:
            self.assertEqual(images[key], saved[key], key)
        self.assertEqual(images['noa'], 'example/noa@sha256:' + 'b'*64)



    def test_image_enumeration_excludes_disabled_normalization(self):
        workers = {'scope-' + name for name in driver.cf_platform.WORKERS}
        required = {'cfn', 'oxp', 'collector', 'demo-ce', 'operator'}
        sources = {key: key + ':qualified' for key in
                   workers | required | set(driver.settings.ENFORCEMENT_IMAGES)}
        for adapter in ('envoy',):
            for enabled in ('false', 'true'):
                with self.subTest(adapter=adapter, analysis=enabled), \
                     patch.object(driver, 'IMAGE_SOURCES', sources), \
                     patch.object(driver, 'ADAPTER', adapter), \
                     patch.dict(driver.ENV, {'NOA_K8S_ANALYSIS_WORKERS': enabled}):
                    keys = driver.deployment_image_keys()
                    self.assertTrue(required <= keys)
                    self.assertEqual(keys & workers, workers if enabled == 'true' else set())
                    inactive = set(driver.settings.ENFORCEMENT_IMAGES) - set(driver.enforcement_keys())
                    self.assertFalse(keys & inactive)




    def test_envoy_local_build_without_token_packages_only_supported_artifacts(self):
        with patch.object(driver, 'ADAPTER', 'envoy'), patch.object(driver, 'ENV', {}), patch.object(driver, 'build_binaries'), \
             patch.object(driver, 'build_apps'), patch.object(driver.shutil, 'copy2') as copy, \
             patch.object(driver, 'command', return_value='') as command:
            driver.build_local(Path('/tmp/current-binaries'))
        builds = [call.args for call in command.call_args_list if call.args[:2] == ('docker', 'build')]
        self.assertTrue(any(ROOT / 'deployments/docker/Dockerfile.ioc-node-guard' in args for args in builds))
        for args in builds:
            self.assertNotIn('--secret', args)
        self.assertEqual({Path(call.args[0]).name for call in copy.call_args_list},
                         {'ioc-operator', 'ioc_sidecar_core.so', 'install_openshell_cli.py', 'openshell_tunnels.py'})
        self.assertFalse(any(ROOT / 'deployments/docker/Dockerfile.ioc-shadi-host' in call.args
                             for call in command.call_args_list))


    def test_pull_with_build_false_acquires_only_selected_enforcement_images(self):
        for adapter, selected in (
                ('envoy', ('plugin', 'wasm', 'operator', 'mcp-guard', 'node-guard', 'envoy-runtime')),
                ('openshell', ('operator', 'openshell-middleware'))):
            with self.subTest(adapter=adapter), patch.object(driver, 'IMAGE_MODE', 'pull'), \
                 patch.object(driver, 'ADAPTER', adapter), patch.object(driver, 'ENV', {'DEMO_BUILD': 'false'}), \
                 patch.object(driver, 'command', return_value='') as command:
                driver.prepare_images(Path('/tmp/unused'))
                calls = [call.args for call in command.call_args_list]
                self.assertEqual({call[2] for call in calls}, {driver.IMAGE_SOURCES[key] for key in
                    selected})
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
