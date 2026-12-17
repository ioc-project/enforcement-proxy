# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Offline lifecycle regressions: no Docker, Kubernetes, or real credential writes."""
import base64
from contextlib import contextmanager, nullcontext
from copy import deepcopy
import importlib
import json
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest import mock

import yaml

ROOT = Path(__file__).resolve().parents[2]
SCRIPTS = ROOT / 'qualification/mini-kube/example-mas/scripts'


@contextmanager
def native_modules():
    """Protect other demos' same-named modules and restore the import search path."""
    with mock.patch.dict(sys.modules), mock.patch.object(sys, 'path', list(sys.path)):
        for source in SCRIPTS.glob('*.py'):
            sys.modules.pop(source.stem, None)
        sys.path.insert(0, str(SCRIPTS))
        driver = importlib.import_module('run')
        yield driver


def canonical(driver):
    return {'workspace': 'default', 'mas_id': 'canonical-mas', 'workloads': [
        {'workload_ref': f'kubernetes:{driver.NAMESPACE}/Deployment:{driver.names.deployment(role)}',
         'kind': kind, 'agent_id' if kind == 'agent' else 'mcp_server_id': role + '-canonical'}
        for role, kind in driver.identity.ROLES.items()]}


def owned_metadata(driver, name, namespace=None, release=None):
    return {'name': name, 'namespace': namespace or driver.NAMESPACE, 'uid': name + '-uid',
            'resourceVersion': '7',
            'labels': {'app.kubernetes.io/managed-by': 'Helm', 'ioc.cisco.com/demo': 'example-mas-minikube'},
            'annotations': {'meta.helm.sh/release-name': release or driver.helm_deploy.RELEASE,
                            'meta.helm.sh/release-namespace': driver.NAMESPACE}}


class NativeLifecycleTest(unittest.TestCase):
    def test_unqualified_response_defaults_stay_off_and_explicit_opt_in_is_envoy_only(self):
        runtime = self.driver.settings.runtime({})
        self.assertEqual(runtime['A2A_RESPONSE_ENABLED'], 'false')
        self.assertEqual(self.driver.settings.runtime({'A2A_RESPONSE_ENABLED': 'true'})[
            'A2A_RESPONSE_ENABLED'], 'true')
        for adapter in ('openshell',):
            runtime = self.driver.settings.runtime({'A2A_RESPONSE_ENABLED': 'true'}, adapter)
            self.assertEqual(runtime['A2A_RESPONSE_ENABLED'], 'false')

    def setUp(self):
        self.scope = native_modules()
        self.driver = self.scope.__enter__()
        self.addCleanup(self.scope.__exit__, None, None, None)
        self.cluster = mock.Mock(context='ioc-example-mas-review')
        # Any unmocked command would be a regression in these offline tests.
        self.command_guard = mock.patch.object(self.driver, 'command', side_effect=AssertionError('unexpected external command'))
        self.command_guard.start()
        self.addCleanup(self.command_guard.stop)
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        owner = mock.patch.object(self.driver.cli_runtime, 'DEMO', Path(temporary.name))
        owner.start()
        self.addCleanup(owner.stop)
        config = self.driver.cli_runtime.config_path(self.cluster)
        state = config.parent / 'state'
        state.mkdir(parents=True)
        (state / 'selected-identity.json').write_text('{}')
        cli = self.driver.cli_runtime
        cli.onboarding(self.cluster, adapter='envoy', fabric={'management_url': 'http://127.0.0.1:9000'})
        (state / 'installation.json').write_text(json.dumps({
            'name': cli.NAME, 'infra': 'kubernetes', 'context': self.cluster.context,
            'root': str(config.parent.resolve()), 'namespace': cli.NAMESPACE,
            'operator_namespace': cli.OPERATOR_NAMESPACE, 'release': cli.RELEASE,
            'identity_source': cli.SOURCE}))

    def test_changed_binding_restarts_physical_cfn_deployment(self):
        owner = self.driver.onboarding
        self.cluster.forward.return_value = nullcontext('http://127.0.0.1:19000')
        with mock.patch.object(owner.cli_runtime.demo_cli, 'require_installed'), \
                mock.patch.object(owner.cli_runtime.demo_cli, 'invoke', return_value={
                    'results': [{'changed': True, 'workspace_id': 'workspace'}]}):
            self.assertEqual(owner.bind(self.cluster, {}), 'workspace')
        self.cluster.kubectl.assert_called_once_with('-n', self.driver.NAMESPACE, 'rollout', 'restart',
                                                    'deployment/ioc-cfn-svc')

    def test_canonical_identity_callback_targets_physical_ce_service(self):
        ids = canonical(self.driver)
        path = self.driver.cli_runtime.DEMO / 'identities.json'
        path.write_text(json.dumps(ids))
        values = self.driver.chart_values.values(mas_id=ids['mas_id'], activate=False, env={'ADAPTER_IDENTITY_CONFIG': str(path)})
        rules = json.loads(values['configs']['event-rules.yaml'])['rules']
        self.assertEqual(rules[0]['callback_url'], 'http://ioc-cf-demo-ce:18000/events')

    def test_empty_scope_endpoint_from_shell_overrides_owner_file(self):
        settings = self.driver.settings
        with mock.patch.object(settings, 'load', return_value={'SCOPE_API_URL': 'http://owner'}):
            env = settings.environment(environ={'SCOPE_API_URL': ''})
        self.assertEqual(env['SCOPE_API_URL'], '')

    def test_existing_owned_registry_loads_digests_without_downgrading_full_release(self):
        driver, cluster = self.driver, self.cluster
        images = driver.image_manager
        metadata = owned_metadata(driver, 'demo-registry', driver.OPERATOR_NAMESPACE)
        cluster.kubectl.return_value = json.dumps({'metadata': metadata})
        cluster.forward.return_value = nullcontext('http://127.0.0.1:43210')
        import native_images
        native_runtime = mock.patch.object(native_images, 'node_runtime', return_value='docker')
        native_runtime.start()
        self.addCleanup(native_runtime.stop)
        public = {key: 'fixture/' + key + ':test' for key in (*images.native_keys('envoy'), 'example-mas')}
        digest = 'sha256:' + '1' * 64
        def command(*args):
            if args[:2] == ('crane', 'digest'):
                return digest + '\n'
            return ''
        with mock.patch.object(images, 'command', side_effect=command) as commands, \
                mock.patch.object(driver.helm_deploy, 'install_resolved') as install:
            loaded = images.load(cluster, public, {'DEMO_ADAPTER': 'envoy'})
        install.assert_not_called()
        self.assertEqual(loaded, {key: 'localhost:5000/' + key + '@' + digest for key in public})
        self.assertEqual(sum(call.args[:2] == ('docker', 'save') for call in commands.call_args_list), len(public))
        self.assertFalse(any('configmap/demo-images' in call.args for call in cluster.kubectl.call_args_list))

    def test_foreign_registry_is_rejected_before_helm_or_native_image_publication(self):
        driver, cluster = self.driver, self.cluster
        metadata = owned_metadata(driver, 'demo-registry', driver.OPERATOR_NAMESPACE, release='foreign')
        cluster.kubectl.return_value = json.dumps({'metadata': metadata})
        with mock.patch.object(driver.image_manager, 'command', return_value='') as commands, \
                mock.patch.object(driver.helm_deploy, 'install_resolved') as install:
            with self.assertRaisesRegex(ValueError, 'outside this exact demo release'):
                driver.image_manager.load(cluster, {}, {'DEMO_ADAPTER': 'envoy'})
        install.assert_not_called()
        cluster.forward.assert_not_called()
        self.assertFalse(any(call.args[0] in ('crane', 'docker') for call in commands.call_args_list))

    def test_missing_registry_with_full_release_catalogue_never_downgrades_stack(self):
        driver, cluster = self.driver, self.cluster
        cluster.kubectl.side_effect = ['', 'configmap/demo-images\n']
        with mock.patch.object(driver.image_manager, 'command', return_value=''), \
                mock.patch.object(driver.helm_deploy, 'install_resolved') as install:
            with self.assertRaisesRegex(ValueError, 'full release lost its registry'):
                driver.image_manager.load(cluster, {}, {'DEMO_ADAPTER': 'envoy'})
        install.assert_not_called()
        cluster.forward.assert_not_called()

    def test_switch_retires_old_generation_before_first_full_release_update(self):
        driver, cluster = self.driver, self.cluster
        ids = canonical(driver)
        original = deepcopy(ids)
        events = []
        env = {'DEMO_ADAPTER': 'envoy', 'DEMO_BOOTSTRAP': 'no'}
        owner = Path('/owner/canonical-identities.yaml')
        def prepare(*args):
            events.append('retire-old-generation')
            self.assertEqual(args[1], original)
            self.assertEqual(args[2], 'envoy')
        def install(*args, **kwargs):
            events.append('full-release-update')
            self.assertEqual(events[0], 'retire-old-generation')
            self.assertFalse(kwargs['activate'])
            return []
        with mock.patch.object(driver.chart_values, 'values', return_value={'images': {'node-guard': 'guard'}}), \
                mock.patch.object(driver.node_guard_transition, 'check_backends'), \
                mock.patch.object(driver.image_manager, 'prepare'), \
                mock.patch.object(driver.image_manager, 'load', return_value={}), \
                mock.patch.object(driver, 'namespaces'), mock.patch.object(driver, 'credentials'), \
                mock.patch.object(driver.helm_deploy, 'install_istio'), \
                mock.patch.object(driver.qualification, 'ensure'), \
                mock.patch.object(driver.adapter_transition, 'prepare', side_effect=prepare) as retirement, \
                mock.patch.object(driver, 'install', side_effect=install), \
                mock.patch.object(driver.cf_platform, 'initialize'), \
                mock.patch.object(driver.onboarding, 'bind'), \
                mock.patch.object(driver, 'activate') as activate:
            driver.up(cluster, env, ids, owner)
        self.assertEqual(events, ['retire-old-generation', 'full-release-update'])
        self.assertEqual(ids, original)
        retirement.assert_called_once()
        activate.assert_called_once_with(cluster, {}, env, ids, owner)

    def test_transition_failure_prevents_full_release_rewrite(self):
        driver, cluster = self.driver, self.cluster
        with mock.patch.object(driver.chart_values, 'values', return_value={'images': {'node-guard': 'guard'}}), \
                mock.patch.object(driver.node_guard_transition, 'check_backends'), \
                mock.patch.object(driver.image_manager, 'prepare'), \
                mock.patch.object(driver.image_manager, 'load', return_value={}), \
                mock.patch.object(driver, 'namespaces'), mock.patch.object(driver, 'credentials'), \
                mock.patch.object(driver.helm_deploy, 'install_istio'), \
                mock.patch.object(driver.qualification, 'ensure'), \
                mock.patch.object(driver.adapter_transition, 'prepare', side_effect=ValueError('owner mismatch')), \
                mock.patch.object(driver, 'install') as install:
            with self.assertRaisesRegex(ValueError, 'owner mismatch'):
                driver.up(cluster, {'DEMO_ADAPTER': 'envoy'}, canonical(driver), Path('/owner/identities.yaml'))
        install.assert_not_called()

    def test_register_ce_does_not_rewrite_or_stop_application(self):
        driver, cluster = self.driver, self.cluster
        owner = driver.cli_runtime.DEMO / 'canonical.json'
        owner.write_text(json.dumps(canonical(driver)))
        env = {'ADAPTER_IDENTITY_CONFIG': str(owner), 'DEMO_BOOTSTRAP': 'no', 'DEMO_ADAPTER': 'envoy'}
        with mock.patch.object(driver.helm_deploy, 'render', return_value=('', [])), \
                mock.patch.object(driver.cli_runtime, 'ce_patches', return_value=[]), \
                mock.patch.object(driver.cli_runtime.demo_cli, 'invoke', return_value={}) as invoke, \
                mock.patch.object(driver.onboarding, 'associate') as associate, \
                mock.patch.object(driver.onboarding, 'provision') as provision, \
                mock.patch.object(driver, 'install') as install, \
                mock.patch.object(driver.image_manager, 'prepare') as prepare:
            driver.dispatch(SimpleNamespace(action='register-ce', adapter=None), cluster, env)
        path, action = invoke.call_args.args
        self.assertEqual(action, 'ce-up')
        self.assertEqual(yaml.safe_load(path.read_text())['ce']['workloads'], ['deployment/ioc-cf-demo-ce'])
        associate.assert_called_once()
        provision.assert_not_called(); install.assert_not_called(); prepare.assert_not_called()
        cluster.kubectl.assert_not_called()

    def test_envoy_install_discovers_actual_api_egress_without_mutating_input_values(self):
        driver, cluster = self.driver, self.cluster
        service = {'metadata': {'name': 'kubernetes', 'namespace': 'default'},
                   'spec': {'clusterIP': '10.96.0.1', 'ports': [{'name': 'https', 'port': 443, 'targetPort': 8443}]}}
        slices = {'items': [{'metadata': {'namespace': 'default', 'labels': {'kubernetes.io/service-name': 'kubernetes'}},
                             'addressType': 'IPv4', 'ports': [{'name': 'https', 'port': 8443}],
                             'endpoints': [{'conditions': {'ready': True}, 'addresses': ['192.168.49.2']}]}]}
        cluster.kubectl.side_effect = [json.dumps(service), json.dumps(slices)]
        with mock.patch.object(driver.settings, 'enforcement_selection', return_value=('pull', {})):
            values = driver.chart_values.values(env={'DEMO_ADAPTER': 'envoy'}, activate=False)
            openshell = driver.chart_values.values(env={'DEMO_ADAPTER': 'openshell'}, activate=False)
        self.assertTrue(values['protectedLocal'])
        self.assertFalse(openshell['protectedLocal'])
        before = deepcopy(values)
        rendered = []
        def render(command, **kwargs):
            rendered.append(deepcopy(kwargs['resolved']))
            return '', []
        def invoke(path, action):
            self.assertEqual(action, 'apply-platform')
            config = yaml.safe_load(path.read_text())
            values_path = Path(config['platform']['values_files'][0])
            self.assertEqual(json.loads(values_path.read_text()), rendered[0])
            return {'phase': 'Applied', 'readiness_pending': True}
        with mock.patch.object(driver.helm_deploy, 'render', side_effect=render), \
                mock.patch.object(driver.cli_runtime.demo_cli, 'invoke', side_effect=invoke), \
                mock.patch.object(driver.helm_deploy, 'upgrade_flags', return_value=[]):
            driver.helm_deploy.install_resolved(cluster, driver.command, values)
        self.assertEqual(rendered[0]['apiServerEgress'], [{'cidr': '10.96.0.1/32', 'port': 443},
                                                       {'cidr': '192.168.49.2/32', 'port': 8443}])
        self.assertEqual(values, before)
        self.assertEqual(cluster.kubectl.call_count, 2)

    def test_generated_owned_credentials_are_preserved_on_repeated_startup(self):
        driver, cluster = self.driver, self.cluster
        stored = {}
        def kubectl(*args):
            name = next(arg.removeprefix('secret/') for arg in args if arg.startswith('secret/'))
            return json.dumps(stored[name]) if name in stored else ''
        def apply(objects):
            for value in objects:
                value = deepcopy(value)
                value['data'] = {key: base64.b64encode(raw.encode()).decode() for key, raw in value.pop('stringData').items()}
                stored[value['metadata']['name']] = value
        cluster.kubectl.side_effect = kubectl
        cluster.apply.side_effect = apply
        driver.credentials(cluster, {})
        from tests.demos.test_example_mas_k8s_platform import render
        objects = render()
        auth = base64.b64decode(stored['demo-credentials']['data']['neo4j-auth']).decode()
        worker = next(obj for obj in objects if obj['kind'] == 'Deployment' and
                      obj['spec']['template']['metadata']['labels'].get('app') == 'norm')
        env = {v['name']: v for v in worker['spec']['template']['spec']['containers'][0]['env']}
        self.assertEqual(env['NEO4J_USERNAME']['value'], auth.split('/', 1)[0])
        self.assertEqual(env['NEO4J_HOST']['value'], 'ioc-neo4j:7687')
        before = deepcopy(stored)
        self.assertEqual(set(stored), {'demo-credentials', 'demo-worker-env'})
        cluster.apply.reset_mock()
        driver.credentials(cluster, {})
        self.assertEqual(stored, before)
        cluster.apply.assert_not_called()
        for value in stored.values():
            self.assertEqual(value['metadata']['labels']['ioc.cisco.com/demo'], 'example-mas-minikube')
            self.assertEqual(value['metadata']['annotations']['ioc.cisco.com/installation'], 'example-mas-minikube')

    def test_foreign_or_incomplete_existing_credentials_are_never_replaced(self):
        driver, cluster = self.driver, self.cluster
        for metadata in ({'name': 'demo-credentials', 'namespace': driver.NAMESPACE},
                         {'name': 'demo-credentials', 'namespace': driver.NAMESPACE,
                          'labels': {'ioc.cisco.com/demo': 'example-mas-minikube'},
                          'annotations': {'ioc.cisco.com/installation': 'example-mas-minikube'}}):
            with self.subTest(metadata=metadata):
                cluster.kubectl.return_value = json.dumps({'metadata': metadata, 'data': {}})
                with self.assertRaisesRegex(ValueError, 'complete owned contract'):
                    driver.credentials(cluster, {})
                cluster.apply.assert_not_called()

    def test_foreign_worker_secret_is_rejected_before_supplied_provider_overwrite(self):
        driver, cluster = self.driver, self.cluster
        # Generate the owned prerequisite through the mock API so it follows the real Secret contract.
        cluster.kubectl.return_value = ''
        driver.credentials(cluster, {})
        owned = deepcopy(next(value for call in cluster.apply.call_args_list
                              for value in call.args[0]
                              if value['metadata']['name'] == 'demo-credentials'))
        owned['data'] = {key: base64.b64encode(raw.encode()).decode()
                         for key, raw in owned.pop('stringData').items()}
        cluster.apply.reset_mock()
        foreign = {'metadata': {'name': 'demo-worker-env', 'namespace': driver.NAMESPACE},
                   'data': {'OPENAI_API_KEY': base64.b64encode(b'foreign-fixture-only').decode()}}
        before = deepcopy(foreign)
        cluster.kubectl.side_effect = [json.dumps(owned), json.dumps(foreign)]
        with self.assertRaisesRegex(ValueError, 'complete owned contract'):
            driver.credentials(cluster, {'OPENAI_API_KEY': 'replacement-fixture-only'})
        cluster.apply.assert_not_called()
        self.assertEqual(foreign, before)

    def test_foreign_qualification_record_is_preserved_before_measurement_or_apply(self):
        driver, cluster = self.driver, self.cluster
        cluster.kubectl.return_value = json.dumps({'metadata': {'labels': {'ioc.cisco.com/demo': 'foreign'}}})
        runner = mock.Mock()
        with mock.patch.object(driver.qualification, 'ensure_release_bundle') as qualify:
            with self.assertRaisesRegex(ValueError, 'another installation'):
                driver.qualification.ensure(cluster, {}, {}, runner, source_images={})
        qualify.assert_not_called()
        runner.assert_not_called()
        cluster.apply.assert_not_called()

    def test_stop_rejects_foreign_named_deployment_before_any_mutation(self):
        driver, cluster = self.driver, self.cluster
        name = driver.names.deployment('coordinator')
        foreign = {'metadata': owned_metadata(driver, name, release='foreign'), 'spec': {'replicas': 1}}
        cluster.kubectl.side_effect = ['', json.dumps(foreign)]
        with self.assertRaisesRegex(ValueError, 'outside this exact demo release'):
            driver.stop(cluster)
        cluster.apply.assert_not_called()
        self.assertFalse(any('patch' in call.args or 'scale' in call.args for call in cluster.kubectl.call_args_list))

    def test_stop_uses_exact_owner_preconditions_and_waits_for_retirement_and_drain(self):
        driver, cluster = self.driver, self.cluster
        source_meta = owned_metadata(driver, driver.SOURCE, driver.OPERATOR_NAMESPACE, release='example-mas')
        source_meta['annotations']['meta.helm.sh/release-namespace'] = driver.OPERATOR_NAMESPACE
        source = {'metadata': source_meta, 'data': {'identity.yaml': json.dumps(canonical(driver))}}
        deployment = {'metadata': owned_metadata(driver, driver.names.deployment('coordinator')), 'spec': {'replicas': 1}}
        events, patches = [], []
        pod_reads = iter([{'items': [{'metadata': {'name': 'draining-old-pod'}}]}, {'items': []}])
        def kubectl(*args):
            if 'patch' in args:
                patches.append(json.loads(args[args.index('--patch') + 1]))
                events.append('patch')
                return ''
            if 'configmap/' + driver.SOURCE in args:
                return json.dumps(source)
            if 'deployment/' + deployment['metadata']['name'] in args:
                return json.dumps(deployment)
            if 'pods' in args:
                events.append('observe-drain')
                return json.dumps(next(pod_reads))
            return ''
        cluster.kubectl.side_effect = kubectl
        with mock.patch.object(driver, 'retired', side_effect=lambda _: events.append('retirement-confirmed')), \
                mock.patch.object(driver.cli_runtime.demo_cli, 'invoke',
                                  side_effect=lambda _, action, **kwargs: events.append('cli-' + action)), \
                mock.patch.object(driver.time, 'sleep'):
            driver.stop(cluster)
        self.assertEqual(events, ['cli-retire', 'patch', 'cli-down', 'retirement-confirmed', 'observe-drain', 'observe-drain'])
        for patch, metadata in zip(patches, (deployment['metadata'],), strict=True):
            self.assertEqual(patch[:2], [{'op': 'test', 'path': '/metadata/uid', 'value': metadata['uid']},
                                        {'op': 'test', 'path': '/metadata/resourceVersion', 'value': metadata['resourceVersion']}])
        self.assertEqual(patches[0][-1], {'op': 'replace', 'path': '/spec/replicas', 'value': 0})
        cluster.apply.assert_not_called()


if __name__ == '__main__':
    unittest.main()
