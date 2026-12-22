# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Real CLI plans for demo-owned Kubernetes inputs; no native mutations."""
import importlib.util
import importlib
from contextlib import contextmanager
import json
import re
from pathlib import Path
import sys
import subprocess
import yaml
import tempfile
import unittest
from unittest.mock import Mock, patch
from importlib import metadata
from contextlib import nullcontext
from copy import deepcopy

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts/lib'))
sys.path.insert(0, str(ROOT / 'cli/src'))


def runtime(demo):
    folder = 'runtime' if demo == 'noa' else 'scripts'
    path = ROOT / 'qualification/mini-kube' / demo / folder / 'cli_runtime.py'
    spec = importlib.util.spec_from_file_location(demo.replace('-', '_') + '_cli', path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.runtime


@contextmanager
def onboarding(demo):
    directory = ROOT / 'qualification/mini-kube' / demo / ('runtime' if demo == 'noa' else 'scripts')
    with patch.dict(sys.modules), patch.object(sys, 'path', [str(directory), *sys.path]):
        for source in directory.glob('*.py'):
            sys.modules.pop(source.stem, None)
        yield importlib.import_module('onboarding')


class KubernetesCLIContractTest(unittest.TestCase):
    def test_clickhouse_bridge_targets_a_rendered_amqp_service(self):
        for demo in ('noa', 'example-mas'):
            with self.subTest(demo=demo):
                chart = ROOT / 'qualification/mini-kube' / demo / 'helm'
                rendered = subprocess.check_output(['helm', 'template', 'demo', str(chart)], text=True)
                objects = [obj for obj in yaml.safe_load_all(rendered) if obj]
                config = next(obj for obj in objects if obj['kind'] == 'ConfigMap'
                              and obj['metadata']['name'] == 'demo-platform-configs')
                sql = config['data']['init-scope-clickhouse.sql']
                host, port = re.search(r"rabbitmq_host_port\s*=\s*'([^:']+):(\d+)'", sql).groups()
                services = {obj['metadata']['name']: obj['spec'] for obj in objects if obj['kind'] == 'Service'}
                self.assertIn(host, services)
                self.assertIn(int(port), [entry['port'] for entry in services[host]['ports']])

    def test_old_installed_package_is_rejected_before_invocation(self):
        import demo_cli
        import os
        import venv
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            venv.EnvBuilder(with_pip=False).create(root / 'venv')
            site = next((root / 'venv/lib').glob('python*/site-packages'))
            package = site / 'ioc_proxy_cli'
            package.mkdir()
            (package / '__init__.py').write_text('__version__ = "0.1.0"\n')
            marker = root / 'invoked'
            (package / '__main__.py').write_text('from pathlib import Path\nPath(' + repr(str(marker)) + ').touch()\n')
            with patch.object(demo_cli.metadata, 'version', return_value='0.1.0'), \
                    patch.object(demo_cli.sys, 'executable', str(root / 'venv/bin/python')), \
                    patch.dict(os.environ, {'PYTHONPATH': str(ROOT / 'cli/src')}):
                with self.assertRaisesRegex(demo_cli.DemoCLIError, 'older') as caught:
                    demo_cli.invoke('/tmp/setup.json', 'platform-up')
                self.assertEqual(caught.exception.code, 'cli_incompatible')
            self.assertFalse(marker.exists())

    def test_six_cells_keep_exact_source_release_and_staged_plan(self):
        from qualification.infra.api import Setup
        # A wheel and the checkout have different absolute bundled-resource paths.
        # Compare plans using the chart from the same isolated installed interpreter.
        installed_chart = subprocess.run(
            [sys.executable, '-I', '-c',
             'from ioc_proxy_cli.resources import CHART; print(CHART)'],
            capture_output=True, text=True, check=True).stdout.strip()
        for demo in ('noa', 'example-mas'):
            driver = runtime(demo)
            for adapter in ('envoy', 'openshell'):
                with self.subTest(demo=demo, adapter=adapter), tempfile.TemporaryDirectory() as folder:
                    root = Path(folder)
                    identity = {'workspace': 'default', 'mas_id': 'mas', 'workloads': [
                        {'workload_ref': f'kubernetes:{driver.NAMESPACE}/Deployment:member',
                         'kind': 'agent', 'agent_id': 'agent'}]}
                    original = root / 'canonical.json'
                    original.write_text(json.dumps(identity))
                    values = {'operator': {'installationID': driver.NAME,
                        'identities': {driver.SOURCE: {'namespace': driver.NAMESPACE,
                            'adapter': adapter, 'identity': json.dumps(identity)}},
                        'release': {'bundleConfigMap': 'fixture-release'},
                        'istio': {'telemetryProvider': 'fixture-otel'},
                        'runtime': {'CF_ENFORCEMENT_ADDRESS': 'cf:9003',
                            'BOUNDARY_ACTIVITY_ENABLED': 'false',
                            'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'false',
                            'BOUNDARY_OTLP_ALLOW_INSECURE_LOCAL': 'false'}}}
                    if adapter == 'openshell':
                        # Render-only substrate declarations: no images or cluster
                        # are accessed, and this does not qualify a live CNI.
                        values['openshell'] = {'cniQualified': True, 'agentSandboxInstalled': True}
                        values['operator']['runtime'].update({key: 'fixture/native@sha256:' + 'a' * 64
                            for key in ('OPENSHELL_GATEWAY_IMAGE', 'OPENSHELL_SANDBOX_IMAGE',
                                        'OPENSHELL_SUPERVISOR_IMAGE', 'OPENSHELL_CLIENT_IMAGE', 'OPENSHELL_MIDDLEWARE_IMAGE')})
                    cluster = Mock(context='ioc-test')
                    cluster.kubectl.return_value = ''
                    with patch.object(driver, 'DEMO', root):
                        path = driver.configure(cluster, values, original, identity)
                        setup = Setup(path)
                        with patch('ioc_proxy_cli.operations.CHART', Path(installed_chart)):
                            plan = setup.plan('enroll')
                        self.assertEqual(driver.demo_cli.invoke(path, 'plan', options=('--action', 'enroll')), plan)
                        self.assertEqual(plan['name'], driver.NAME)
                        self.assertEqual(setup.config.data['kubernetes']['identity_source'], driver.SOURCE)
                        helm = next(s['argv'] for s in plan['steps'] if 'argv' in s)
                        self.assertEqual(helm[2], driver.RELEASE)
                        self.assertNotIn('wait-active', [s.get('operation') for s in plan['steps']])
                        from ioc_proxy_cli.operations import proxy_values
                        rendered = proxy_values(setup.config, setup.identity())
                        self.assertEqual(set(rendered['operator']['identities']), {driver.SOURCE})
                        self.assertEqual(json.loads(rendered['operator']['identities'][driver.SOURCE]['identity']), identity)
                        self.assertEqual(json.loads(original.read_text()), identity)
                        from ioc_proxy_cli.resources import CHART
                        output = subprocess.run(['helm', 'template', driver.RELEASE, str(CHART),
                            '--namespace', driver.OPERATOR_NAMESPACE, '-f', str(setup.config.state / 'proxy-values.yaml')],
                            capture_output=True, text=True, check=True)
                        sources = [obj for obj in yaml.safe_load_all(output.stdout) if obj and
                                   obj['kind'] == 'ConfigMap' and obj['metadata']['name'] == driver.SOURCE]
                        self.assertEqual(len(sources), 1)
                        self.assertEqual(json.loads(sources[0]['data']['identity.yaml']), identity)

    def test_unowned_existing_source_refuses_before_writing(self):
        driver = runtime('noa')
        with tempfile.TemporaryDirectory() as folder, patch.object(driver, 'DEMO', Path(folder)):
            cluster = Mock(context='ioc-test')
            cluster.kubectl.return_value = 'configmap/noa-identities\n'
            with self.assertRaisesRegex(ValueError, 'legacy|receipt'):
                driver.check_ownership(cluster)
            self.assertFalse(driver.config_path(cluster).exists())

    def test_platform_only_status_uses_existing_cli_platform_config(self):
        for demo in ('noa', 'example-mas'):
            driver = runtime(demo)
            with self.subTest(demo=demo), tempfile.TemporaryDirectory() as folder, patch.object(driver, 'DEMO', Path(folder)):
                cluster = Mock(context='ioc-test')
                path = driver.config_path(cluster).parent / 'platform.json'
                path.parent.mkdir(parents=True)
                path.write_text('{}')
                with patch.object(driver.demo_cli, 'invoke') as invoke:
                    driver.status(cluster)
                    invoke.assert_called_once_with(path, 'status')

    def test_upgrade_preserves_receipted_proxy_when_platform_is_prepared_first(self):
        from qualification.infra.config import Config
        from qualification.infra.staged import select
        for demo in ('noa', 'example-mas'):
            driver = runtime(demo)
            with self.subTest(demo=demo), tempfile.TemporaryDirectory() as folder, patch.object(driver, 'DEMO', Path(folder)):
                cluster = Mock(context='ioc-test')
                path = driver.config_path(cluster)
                state = path.parent / 'state'
                state.mkdir(parents=True)
                kube = dict(context=cluster.context, namespace=driver.NAMESPACE, release=driver.RELEASE,
                            operator_namespace=driver.OPERATOR_NAMESPACE, identity_source=driver.SOURCE)
                receipt = dict(name=driver.NAME, infra='kubernetes', root=str(path.parent.resolve()), **kube)
                (state / 'installation.json').write_text(json.dumps(receipt))
                (state / 'selected-identity.json').write_text('{}')
                old = dict(schema_version=1, name=driver.NAME, infra='kubernetes', kubernetes=kube,
                           state_directory=str(state), adapter='envoy', platform=dict(cf_address='cf:8000'),
                           proxy=dict(values_file='proxy-values.json'), mas=dict(identity_file='canonical.json'))
                legacy = path.with_name('setup.json')
                legacy.write_text(json.dumps(dict(old, name='other')))
                with self.assertRaisesRegex(ValueError, 'different installation'):
                    driver.onboarding(cluster)
                self.assertFalse(path.exists())
                legacy.write_text(json.dumps(old))
                driver.onboarding(cluster, platform={'chart': 'chart', 'namespace': driver.NAMESPACE})
                self.assertEqual(select(Config.load(path), 'retire').state, state.resolve())
                with patch.object(driver.demo_cli, 'invoke') as invoke:
                    driver.retire(cluster)
                    invoke.assert_called_once_with(path, 'retire')

    def test_retirement_requires_receipt_and_retained_identity(self):
        driver = runtime('noa')
        with tempfile.TemporaryDirectory() as folder, patch.object(driver, 'DEMO', Path(folder)):
            with patch.object(driver.demo_cli, 'invoke') as invoke:
                with self.assertRaisesRegex(ValueError, 'receipt|enrollment'):
                    driver.down(Mock(context='ioc-test'))
                invoke.assert_not_called()

    def test_retirement_passes_exact_observed_source_to_cli(self):
        for demo in ('noa', 'example-mas'):
            driver = runtime(demo)
            with self.subTest(demo=demo), tempfile.TemporaryDirectory() as folder, patch.object(driver, 'DEMO', Path(folder)):
                cluster = Mock(context='ioc-test')
                path = driver.config_path(cluster)
                state = path.parent / 'state'
                state.mkdir(parents=True)
                for file in (path, state / 'installation.json', state / 'selected-identity.json'):
                    file.write_text('{}')
                source = {'metadata': {'uid': 'exact', 'resourceVersion': '13'}, 'data': {'identity.yaml': 'original'}}
                with patch.object(driver.demo_cli, 'invoke') as invoke:
                    driver.retire(cluster, source=source)
                    self.assertEqual(invoke.call_args.args, (path, 'retire'))
                    options = invoke.call_args.kwargs['options']
                    self.assertEqual(options[0], '--expected-source-file')
                    self.assertEqual(json.loads(Path(options[1]).read_text()), source)
                    self.assertEqual(Path(options[1]).stat().st_mode & 0o777, 0o600)

    def test_noa_native_projection_keeps_canonical_owner_artifact(self):
        driver = runtime('noa')
        with tempfile.TemporaryDirectory() as folder, patch.object(driver, 'DEMO', Path(folder)):
            original = Path(folder) / 'canonical.json'
            supplied = {'workspace': 'default', 'mas_id': 'mas', 'workloads': [
                {'workload_ref': 'kubernetes:ioc-noa-demo/Deployment:' + name,
                 'kind': 'agent', 'agent_id': name} for name in ('caller', 'worker')]}
            original.write_text(json.dumps(supplied))
            before = original.read_bytes()
            projected = dict(supplied, workloads=supplied['workloads'][1:])
            values = {'operator': {'identities': {driver.SOURCE: {
                'namespace': driver.NAMESPACE, 'adapter': 'openshell',
                'identity': json.dumps(projected)}}, 'runtime': {'CF_ENFORCEMENT_ADDRESS': 'cf:9003'}}}
            cluster = Mock(context='ioc-test')
            cluster.kubectl.return_value = ''
            path = driver.configure(cluster, values, original, supplied)
            selected = Path(yaml.safe_load(path.read_text())['proxy']['identity_file'])
            self.assertNotEqual(selected, original)
            self.assertEqual(json.loads(selected.read_text()), projected)
            self.assertEqual(selected.stat().st_mode & 0o777, 0o600)
            self.assertEqual(original.read_bytes(), before)

    def test_empty_revision_uses_saved_retirement_without_rewriting_inputs(self):
        driver = runtime('noa')
        with tempfile.TemporaryDirectory() as folder, patch.object(driver, 'DEMO', Path(folder)):
            cluster = Mock(context='ioc-test')
            path = driver.config_path(cluster)
            state = path.parent / 'state'
            state.mkdir(parents=True)
            for file in (path, state / 'installation.json', state / 'selected-identity.json'):
                file.write_text('{}')
            with patch.object(driver.demo_cli, 'require_installed'), \
                    patch.object(driver.demo_cli, 'invoke', return_value={'phase': 'Retired'}) as invoke:
                driver.enroll(cluster, None, None, {'workloads': []})
            invoke.assert_called_once_with(path, 'down')
            self.assertEqual(path.read_text(), '{}')

    def test_installed_cli_json_error_code_is_preserved(self):
        import demo_cli
        result = Mock(returncode=2, stdout=json.dumps({'ok': False, 'error': {
            'code': 'runtime_not_ready', 'message': 'Current bindings did not qualify'}}))
        with patch.object(demo_cli, 'require_installed'), \
                patch.object(demo_cli.subprocess, 'run', return_value=result) as run:
            with self.assertRaises(demo_cli.DemoCLIError) as caught:
                demo_cli.invoke('/tmp/demo-setup.json', 'enroll', environment={'PYTHONPATH': '/checkout/cli/src'})
        self.assertEqual(caught.exception.code, 'runtime_not_ready')
        self.assertEqual(run.call_args.args[0][:3], [sys.executable, '-I', str(ROOT / 'qualification/runner.py')])
        self.assertNotIn('PYTHONPATH', run.call_args.kwargs['env'])

    def test_missing_package_stops_before_subprocess(self):
        import demo_cli
        with patch.object(demo_cli.metadata, 'version', side_effect=metadata.PackageNotFoundError), \
                patch.object(demo_cli.subprocess, 'run') as run:
            with self.assertRaises(demo_cli.DemoCLIError) as caught:
                demo_cli.invoke('/tmp/setup.json', 'enroll')
        self.assertEqual(caught.exception.code, 'cli_not_installed')
        run.assert_not_called()

    def test_concurrent_owner_input_generation_refuses_same_profile(self):
        import demo_cli
        with tempfile.TemporaryDirectory() as folder:
            with demo_cli.operation_lock(Path(folder)):
                with self.assertRaisesRegex(demo_cli.DemoCLIError, 'another demo operation'):
                    with demo_cli.operation_lock(Path(folder)):
                        self.fail('concurrent ownership accepted')
            with demo_cli.operation_lock(Path(folder)):
                pass

    def test_management_config_retains_origin_across_forward_ports(self):
        from qualification.infra.api import Setup
        for demo in ('noa', 'example-mas'):
            driver = runtime(demo)
            with self.subTest(demo=demo), tempfile.TemporaryDirectory() as folder, \
                    patch.object(driver, 'DEMO', Path(folder)):
                cluster = Mock(context='ioc-test')
                manifests = {'name': demo, 'agents': [{'key': 'worker', 'name': 'Worker',
                    'workload_ref': f'kubernetes:{driver.NAMESPACE}/Deployment:worker'}]}
                original = Path(folder) / 'identities.json'
                paths = []
                for port in (19000, 19001):
                    path = driver.management_config(cluster, 'http://127.0.0.1:' + str(port), {},
                        identity_path=original, registration=manifests)
                    setup = Setup(path)
                    self.assertEqual(setup.plan('register')['steps'][0]['operation'], 'register')
                    self.assertEqual(setup.config.data['ce']['address'], 'ioc-cf-demo-ce:18001')
                    paths.append(setup.config.data['platform']['management_origin'])
                self.assertEqual(paths, [f'kubernetes:ioc-test/namespace:{driver.NAMESPACE}/service:ioc-scale-cf-mgmt-svc:9000'] * 2)

    def test_demo_registration_manifests_produce_accepted_canonical_artifacts(self):
        from qualification.infra.config import Config
        from ioc_proxy_cli.management import registration_manifest, _identity
        for demo in ('noa', 'example-mas'):
            with self.subTest(demo=demo), onboarding(demo) as owner, tempfile.TemporaryDirectory() as folder:
                cluster = Mock(context='ioc-test')
                driver = owner.cli_runtime
                with patch.object(driver, 'DEMO', Path(folder)):
                    selected = Path(folder) / 'identities.json'
                    config = Config.load(driver.management_config(cluster, 'http://127.0.0.1:19000', {},
                        identity_path=selected, registration=owner.registration_manifest()))
                    self.assertEqual(config.path.name, 'ioc.yaml')
                    raw = yaml.safe_load(config.path.read_text())
                    self.assertEqual(raw['version'], 2)
                    self.assertEqual(raw['runtime']['context'], cluster.context)
                    self.assertTrue(all('deployment' in member for member in raw['agents']))
                    self.assertFalse(any(config.root.glob('*.json')))
                    self.assertEqual(registration_manifest(config), owner.registration_manifest())
                    manifest = registration_manifest(config)
                    ids = {entry['key']: 'owned-' + entry['key'] for group in ('agents', 'mcp_servers', 'providers')
                           for entry in manifest.get(group, [])}
                    supplied = _identity(manifest, ids, 'owned-mas')
                    selected.write_text(json.dumps(supplied))
                    identity = importlib.import_module('identity')
                    if demo == 'noa':
                        self.assertEqual(identity.demo_config(env={'ADAPTER_IDENTITY_CONFIG': str(selected)}), supplied)
                    else:
                        self.assertEqual(identity.load(selected), supplied)
                    self.assertEqual(driver.demo_cli.invoke(config.path, 'plan', options=('--action', 'register'))['action'], 'register')

    def test_register_ce_prepares_canonical_policy_without_application_edits(self):
        from ioc_proxy_cli.management import _identity
        for demo in ('noa', 'example-mas'):
            with self.subTest(demo=demo), onboarding(demo) as owner, tempfile.TemporaryDirectory() as folder:
                driver = owner.cli_runtime
                manifest = owner.registration_manifest()
                ids = {entry['key']: 'owned-' + entry['key'] for group in ('agents', 'mcp_servers', 'providers')
                       for entry in manifest.get(group, [])}
                supplied = _identity(manifest, ids, 'owned-mas')
                selected = Path(folder) / 'identity.json'
                selected.write_text(json.dumps(supplied))
                chart_values = importlib.import_module('chart_values')
                helm_deploy = importlib.import_module('helm_deploy')
                env = {'ADAPTER_IDENTITY_CONFIG': str(selected), 'DEMO_ADAPTER': 'envoy'}
                values = chart_values.values(mas_id=supplied['mas_id'], env=env, activate=False, ce_active=True)
                def render(*args, data=None):
                    return subprocess.run([str(arg) for arg in args], input=data, text=True,
                                          capture_output=True, check=True).stdout
                _, desired = helm_deploy.render(render, resolved=values)
                live = {}
                for obj in desired:
                    value = deepcopy(obj)
                    value['metadata'].update(uid='uid-' + value['metadata']['name'], resourceVersion='7')
                    if value['kind'] == 'ConfigMap' and value['metadata']['name'] == 'demo-state':
                        continue  # Supported fresh bootstrap=no platform has no MAS file.
                    if value['metadata']['name'] == 'demo-configs':
                        value['data']['config.json'] = '{"rules": []}'
                        value['data']['owner-unrelated'] = 'keep'
                    live[value['kind'].lower() + '/' + value['metadata']['name']] = value
                before = deepcopy(live)
                cluster = Mock(context='ioc-test')
                cluster.kubectl.side_effect = lambda *args: json.dumps(live[args[3]]) if args[3] in live else ''
                with patch.object(driver, 'DEMO', Path(folder)), patch.object(driver.demo_cli, 'invoke', return_value={}) as invoke:
                    driver.start_ce(cluster, desired)
                    config_path, action = invoke.call_args.args
                    self.assertEqual(action, 'ce-up')
                    config = yaml.safe_load(config_path.read_text())
                    patches = config['ce']['patches']
                    self.assertEqual(len(patches), 4)
                    expected_ce = 'ioc-cf-demo-ce'
                    self.assertEqual(config['ce']['workloads'], ['deployment/' + expected_ce])
                    for item in patches:
                        operations = json.loads(Path(item['file']).read_text())
                        if item['resource'] == 'configmap/demo-state':
                            self.assertEqual(operations, [])
                            create = json.loads(Path(item['create_file']).read_text())
                            self.assertEqual(create['data']['mas-id'], 'owned-mas')
                            self.assertEqual(create['metadata']['annotations']['meta.helm.sh/release-name'], demo + '-demo')
                        else:
                            self.assertEqual([part['path'] for part in operations[:2]], ['/metadata/uid', '/metadata/resourceVersion'])
                            self.assertTrue(all(part['path'].startswith(('/data', '/spec/template')) for part in operations[2:]))
                            if item['resource'] == 'configmap/demo-configs':
                                data = {part['path']: part['value'] for part in operations[2:]}
                                self.assertEqual(set(data), {'/data/config.json', '/data/event-rules.yaml'})
                                self.assertEqual(data['/data/config.json'], values['configs']['config.json'])
                                self.assertIn('owned-', data['/data/config.json'])
                    from qualification.infra.api import Setup
                    plan = Setup(config_path).plan('ce-up')
                    self.assertEqual(plan['action'], 'ce-up')
                    self.assertEqual(live, before)

    def test_pending_legacy_registration_refuses_before_any_cli_request(self):
        for demo in ('noa', 'example-mas'):
            with self.subTest(demo=demo), onboarding(demo) as owner, tempfile.TemporaryDirectory() as folder:
                output = Path(folder)
                (output / 'provisioning-receipt.json').write_text('{"state":"creation_pending"}')
                with patch.object(owner.cli_runtime.demo_cli, 'invoke') as invoke:
                    with self.assertRaisesRegex(ValueError, 'Legacy registration'):
                        if demo == 'noa':
                            owner.prepare(Mock(context='ioc-test'), owner.cli_runtime.NAMESPACE, output, 'envoy', {})
                        else:
                            owner.provision(Mock(context='ioc-test'), {}, output)
                    invoke.assert_not_called()

    def test_shared_chart_apply_preserves_release_and_stages_owner_readiness(self):
        from qualification.infra.api import Setup
        for demo in ('noa', 'example-mas'):
            driver = runtime(demo)
            with self.subTest(demo=demo), tempfile.TemporaryDirectory() as folder, \
                    patch.object(driver, 'DEMO', Path(folder)), \
                    patch.object(driver.demo_cli, 'invoke', return_value={'phase': 'Applied'}) as invoke:
                chart = ROOT / 'qualification/mini-kube' / demo / 'helm'
                driver.apply_platform(Mock(context='ioc-test'), {'stack': {'enabled': False}},
                                      chart, demo + '-demo', server_side=False)
                config, action = invoke.call_args.args
                self.assertEqual(action, 'apply-platform')
                value = yaml.safe_load(config.read_text())
                self.assertEqual(value['platform']['release'], demo + '-demo')
                self.assertEqual(value['platform']['chart'], str(chart))
                self.assertTrue(value['platform']['mutable_values'])
                self.assertFalse(value['platform']['server_side'])
                plan = Setup(config).plan('apply-platform')
                helm = next(step['argv'] for step in plan['steps'] if 'argv' in step)
                self.assertEqual(helm[2], demo + '-demo')
                self.assertNotIn('--wait', helm)
                self.assertIn('--server-side=false', helm)
                self.assertNotIn('wait-platform', [step.get('operation') for step in plan['steps']])

    def test_fresh_registration_resumes_through_cli_with_new_forward_port(self):
        from qualification.infra.api import Setup
        from ioc_proxy_cli.management import Management
        for demo in ('noa', 'example-mas'):
            with self.subTest(demo=demo), onboarding(demo) as owner, tempfile.TemporaryDirectory() as folder:
                output = Path(folder) / 'provisioning'
                cluster = Mock(context='ioc-test')
                responses, posts = {}, []

                def client(config):
                    selected = Mock(base=config.data['platform']['management_url'],
                                    origin=config.data['platform']['management_origin'])
                    def call(path, method='GET', body=None, **kwargs):
                        if path == '/api/workspaces':
                            return {'workspaces': [{'id': 'workspace', 'name': 'Default Workspace', 'cfn_id': 'node'}]}
                        if path == '/api/cognition-fabric-nodes':
                            return {'nodes': [{'id': 'node', 'name': owner.cli_runtime.NAME, 'status': 'online'}]}
                        if method == 'POST':
                            posts.append(deepcopy(body))
                            responses['mas'] = dict(deepcopy(body), id='registered-mas')
                            responses['mas']['mcp_servers'] = [dict(member, id='registered-mcp') for member in body['mcp_servers']]
                            return {'id': 'registered-mas'}
                        return responses['mas']
                    selected.call = call
                    return selected

                def invoke(path, action, *, options=()):
                    return Setup(path).run(action)

                with patch.object(owner.cli_runtime, 'DEMO', Path(folder)), \
                        patch.object(owner.cli_runtime.demo_cli, 'invoke', side_effect=invoke), \
                        patch.object(Management, 'for_config', side_effect=client):
                    for port in (19000, 19001):
                        cluster.forward.side_effect = lambda *args, **kwargs: nullcontext('http://127.0.0.1:' + str(port))
                        if demo == 'noa':
                            owner.prepare(cluster, owner.cli_runtime.NAMESPACE, output, 'envoy', {})
                        else:
                            owner.provision(cluster, {}, output)
                        content = (output / 'identities.json').read_bytes()
                        if port == 19000:
                            original = content
                        self.assertEqual(content, original)
                self.assertEqual(len(posts), 1)
                self.assertEqual(json.loads(original)['mas_id'], 'registered-mas')


if __name__ == '__main__':
    unittest.main()
