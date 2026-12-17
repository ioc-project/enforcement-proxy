# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Docker demo CLI contracts without live Docker or management services."""
import importlib.util
import json
import os
import subprocess
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

import yaml

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts/qualification'))
import docker_cli
import noa_cli


class DockerCLIMigrationTest(unittest.TestCase):
    def test_noa_ce_lifecycle_keeps_the_platform_naming_overlay(self):
        with patch.object(noa_cli, 'load', return_value={'COMPOSE_FILE': str(self.compose)}), \
                patch.object(noa_cli, 'management', return_value={}) as management:
            noa_cli.action(self.owner, 'ce-up', management_url='http://owned.test:9000', cfn_name='owned')
        self.assertEqual(management.call_args.kwargs['compose_files'],
                         [str(self.compose), noa_cli.DEMO / 'compose/compose.platform.yaml',
                          noa_cli.DEMO / 'compose/compose.ce.yaml'])

    def test_noa_overrides_reach_effective_ce_and_platform_models_in_order(self):
        directory = noa_cli.DEMO / 'compose'
        first, last = self.root / 'first.yaml', self.root / 'last.yaml'
        for path, value in ((first, 'first'), (last, 'last')):
            path.write_text(yaml.safe_dump({'volumes': {'ioc_scale_db_data': {'name': value + '-database'}}}))
        cf = ROOT / 'tests/deployments/fixtures/cf139'
        files = [cf / 'compose.yaml', directory / 'compose.yaml', directory / 'compose.envoy.yaml', first, last]
        with patch.object(noa_cli, 'load', return_value={'COMPOSE_FILE': os.pathsep.join(map(str, files))}), \
                patch.object(noa_cli, 'management') as management:
            noa_cli.action(self.owner, 'platform-up', management_url='http://owned.test', cfn_name='owned')
        for key in ('platform_files', 'compose_files'):
            with self.subTest(component=key):
                selected = management.call_args.kwargs[key]
                self.assertEqual(selected[-2:], [str(first), str(last)])
                command = ['docker', 'compose', '--env-file', str(cf / 'env.sample'), '-p', 'overrides-test']
                for path in selected:
                    command.extend(['-f', str(path)])
                env = dict(os.environ, DEMO_ROOT=str(noa_cli.DEMO), DEMO_IDENTITY_DIRECTORY=str(self.root))
                result = subprocess.run([*command, 'config', '--no-consistency', '--no-env-resolution',
                                         '--format', 'json'], env=env, capture_output=True, text=True, check=True)
                model = json.loads(result.stdout)
                self.assertEqual(model['volumes']['ioc_scale_db_data']['name'], 'last-database')
                mounts = model['services']['ioc-scale-db']['volumes']
                self.assertIn('ioc_scale_db_data', [mount['source'] for mount in mounts])

    def test_nonroot_ce_mounts_only_public_mas_file_not_private_identity_directory(self):
        for relative in ('noa/compose/compose.yaml', 'noa/compose/compose.ce.yaml',
                         'example-mas/compose/compose.platform.yaml'):
            with self.subTest(compose=relative):
                data = yaml.safe_load((ROOT / 'qualification/docker-compose' / relative).read_text())
                ce = data['services']['ioc-scale-cf-demo-ce']
                mounts = ce['volumes']
                selected = [v for v in mounts if v['target'] == ce['environment']['CE_MAS_FILE']]
                self.assertEqual(len(selected), 1, 'CE cannot traverse the private 0700 identity directory')
                self.assertTrue(selected[0]['source'].endswith('/mas-id'))
                self.assertTrue(selected[0]['read_only'])
                self.assertFalse(selected[0]['bind']['create_host_path'])
                self.assertFalse(any(v['target'] == '/demo-state' for v in mounts))

    def test_telemetry_job_uses_native_infrastructure_platform_with_amd64_cf_default(self):
        for demo in ('noa', 'example-mas'):
            root = ROOT / 'qualification/docker-compose' / demo
            for platform in ('linux/arm64', 'linux/amd64'):
                with self.subTest(demo=demo, platform=platform):
                    env = {'PATH': os.environ['PATH'], 'HOME': os.environ['HOME'],
                           'DOCKER_DEFAULT_PLATFORM': 'linux/amd64', 'SCOPE_INFRA_PLATFORM': platform,
                           'DEMO_ROOT': str(root), 'IOC_SCALE_DB_USER': 'fixture', 'IOC_SCALE_DB_PASSWORD': 'fixture'}
                    result = subprocess.run(['docker', 'compose', '--env-file', '/dev/null', '-p', 'init-test',
                        '--profile', 'demo-init', '-f', str(root / 'compose/compose.init.yaml'),
                        'config', '--format', 'json'], env=env, text=True, capture_output=True, check=True)
                    job = json.loads(result.stdout)['services']['demo-telemetry-init']
                    self.assertEqual(job.get('platform'), platform)

    def test_cold_platform_waits_for_broker_before_clickhouse_bridge_job(self):
        spec = importlib.util.spec_from_file_location('example_cold_platform',
            ROOT / 'qualification/docker-compose/example-mas/scripts/stack.py')
        example = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(example)
        for demo, stages in [('noa', noa_cli.PLATFORM_STAGES), ('example-mas', example.PLATFORM_STAGES)]:
            ready = set()
            with self.subTest(demo=demo):
                for stage in stages:
                    if stage['action'] == 'run' and 'scope-clickhouse-init' in stage['services']:
                        self.assertIn('rabbitmq', ready,
                            'The ClickHouse RabbitMQ engine cannot initialize before its broker is healthy')
                        self.assertNotEqual(stage.get('container_name'), 'ioc-scope-clickhouse-init',
                            'A retry must not collide with the exited dependency container kept by CF')
                    if stage['action'] == 'up' and stage.get('wait'):
                        ready.update(stage['services'])

    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.owner = self.root / '.env'
        self.compose = self.root / 'compose.yaml'
        self.compose.write_text('services: {ce: {image: "${CE_IMAGE}", environment: {API_KEY: "${API_KEY}"}}}')
        self.identity = self.root / 'automatic/identities.json'
        self.owner.write_text(f'RUNTIME_ADAPTER=envoy\nRUNTIME_STATE_DIRECTORY={self.root / "runtime"}\n'
            f'RUNTIME_IDENTITY_FILE={self.identity}\nCOMPOSE_PROJECT_NAME=demo\nCOMPOSE_FILE={self.compose}\n'
            'CFN_NAME=fixture\nAPI_KEY=owner-secret\nCE_IMAGE=owner:ce\n')
        self.enterContext(patch.object(docker_cli, 'require_installed', return_value='test'))

    def test_one_document_keeps_registration_and_ce_across_adapter_switch(self):
        bootstrap = dict(ce_address='ce:18001', ce_type='CASA')
        manifest = dict(name='demo', agents=[dict(name='worker', key='a',
                        workload_ref='compose:demo/service:worker')])
        self.ce_inputs()
        with patch.object(docker_cli, 'invoke', return_value={}) as invoke:
            docker_cli.management(self.owner, 'register', bootstrap=bootstrap,
                                  compose_files=[self.compose], manifest=manifest)
            docker_cli.management(self.owner, 'ce-up', bootstrap=bootstrap, compose_files=[self.compose])
            docker_cli.runtime(self.owner, 'up')
            self.owner.write_text(self.owner.read_text().replace('ADAPTER=envoy', 'ADAPTER=openshell'))
            docker_cli.runtime(self.owner, 'status')
        path = self.root / 'ioc-proxy-cli/ioc.yaml'
        self.assertEqual([call.args[0] for call in invoke.call_args_list], [path] * 4)
        self.assertEqual(list(path.parent.iterdir()), [path])
        self.assertNotIn('owner-secret', path.read_text())
        data = yaml.safe_load(path.read_text())
        self.assertEqual(data['version'], 2)
        self.assertEqual(data['mas']['mode'], 'register')
        self.assertEqual(data['agents'], [dict(name='worker', key='a', service='worker')])
        self.assertEqual(data['ce']['address'], 'ce:18001')
        self.assertEqual(data['proxy']['adapter'], 'openshell')

    def test_invalid_or_foreign_document_is_never_rewritten(self):
        path = docker_cli.configuration(self.owner)
        original = path.read_text()
        for invalid in ['[]', '', original + 'version: 2\n', original.replace('project: demo', 'project: other'),
                        original.replace('version: 2', 'version: 1')]:
            path.write_text(invalid)
            with self.assertRaises(ValueError):
                docker_cli.configuration(self.owner)
            self.assertEqual(path.read_text(), invalid)

    def test_runtime_preserves_native_owner_and_stable_private_config(self):
        original = self.owner.read_bytes()
        with patch.object(docker_cli, 'invoke', return_value={'completed': True}) as invoke:
            docker_cli.runtime(self.owner, 'up')
            path = invoke.call_args.args[0]
            before = path.stat().st_mtime_ns
            docker_cli.runtime(self.owner, 'down')
        self.assertEqual(invoke.call_args.args[1], 'proxy-down')
        self.assertEqual(path.stat().st_mtime_ns, before)
        config = yaml.safe_load(path.read_text())
        self.assertEqual(config['proxy']['native_environment_file'], str(self.owner))
        self.assertEqual(config['proxy']['native_state_directory'], str(self.root / 'runtime'))
        self.assertEqual(self.owner.read_bytes(), original)
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)

    def test_management_uses_literal_policy_and_adapter_independent_ce_scope(self):
        bootstrap = {'ce_address': 'ce:18001', 'ce_type': 'CASA'}
        self.ce_inputs()
        with patch.object(docker_cli, 'invoke', return_value={}) as invoke:
            docker_cli.management(self.owner, 'ce-up', bootstrap=bootstrap, compose_files=[self.compose],
                environment={'API_KEY': 'stale-secret', 'CE_IMAGE': 'foreign:ce'})
        config = yaml.safe_load(invoke.call_args.args[0].read_text())
        self.assertEqual(config['ce']['profiles'], ['demo-ce'])
        self.assertEqual(config['ce']['service'], 'ioc-scale-cf-demo-ce')
        self.assertTrue(config['ce']['readiness_via_compose'])
        self.assertEqual(invoke.call_args.kwargs['environment']['API_KEY'], 'owner-secret')
        self.assertEqual(invoke.call_args.kwargs['environment']['CE_IMAGE'], 'owner:ce')

    def ce_inputs(self):
        self.identity.parent.mkdir(exist_ok=True)
        (self.identity.parent / 'ce-config.json').write_text('{}')
        (self.identity.parent / 'mas-id').write_text('mas\n')
        self.owner.write_text(self.owner.read_text() + f'DEMO_IDENTITY_DIRECTORY={self.identity.parent}\n'
                              f'DEMO_CE_CONFIG_FILE={self.identity.parent / "ce-config.json"}\n')

    def test_ce_missing_local_inputs_stop_before_cli_or_receipt_changes(self):
        self.ce_inputs()
        receipt = self.root / 'ioc-proxy-cli/management/registration.json'
        receipt.parent.mkdir(parents=True)
        receipt.write_text('{"state":"complete"}')
        before = receipt.read_bytes()
        for name in ('ce-config.json', 'mas-id'):
            path = self.identity.parent / name
            raw = path.read_bytes()
            path.unlink()
            for invalid in ('missing', 'directory'):
                if invalid == 'directory':
                    path.mkdir()
                with self.subTest(name=name, invalid=invalid), patch.object(docker_cli, 'invoke') as invoke:
                    with self.assertRaisesRegex(ValueError, 'Generated CE .*regular readable file'):
                        docker_cli.management(self.owner, 'ce-up', bootstrap={'ce_address':'ce:18001','ce_type':'CASA'},
                                              compose_files=[self.compose])
                    invoke.assert_not_called()
                    self.assertEqual(receipt.read_bytes(), before)
                if invalid == 'directory':
                    path.rmdir()
            path.write_bytes(raw)
        original_open = Path.open
        policy = self.identity.parent / 'ce-config.json'
        def unreadable(path, *args, **kwargs):
            if path == policy:
                raise PermissionError('private filesystem error')
            return original_open(path, *args, **kwargs)
        with patch.object(Path, 'open', unreadable), patch.object(docker_cli, 'invoke') as invoke:
            with self.assertRaisesRegex(ValueError, 'Generated CE policy must be a regular readable file'):
                docker_cli.management(self.owner, 'ce-up', bootstrap={'ce_address':'ce:18001','ce_type':'CASA'},
                                      compose_files=[self.compose])
            invoke.assert_not_called()
            self.assertEqual(receipt.read_bytes(), before)

    def test_noa_fresh_manifest_preserves_all_ids_across_adapters(self):
        manifests = []
        def register(owner, action, **options):
            self.assertEqual(action, 'register')
            manifest = options['manifest']
            manifests.append(manifest)
            self.identity.parent.mkdir(exist_ok=True)
            self.identity.write_text(json.dumps({'workspace': 'default', 'mas_id': 'mas',
                'workloads': [{'kind': 'agent', 'workload_ref': row['workload_ref'], 'agent_id': row['key']}
                              for row in manifest['agents']] + [{'kind': 'mcp_server',
                              'workload_ref': manifest['mcp_servers'][0]['workload_ref'], 'mcp_server_id': 'real-mcp'}],
                'external_destinations': [{'setting': 'AI_GATEWAY_BASE_URL', 'agent_id': 'real-provider'}]}))
            return {'mas_id': 'mas'}
        with patch.object(noa_cli, 'require_installed'), patch.object(noa_cli, 'action', side_effect=register):
            for adapter in ('envoy', 'openshell'):
                self.owner.write_text(self.owner.read_text().replace('RUNTIME_ADAPTER=envoy', 'RUNTIME_ADAPTER=' + adapter))
                noa_cli.register(self.owner, management_url='http://management.invalid:9000', cfn_name='fixture')
        self.assertTrue(all(manifest == manifests[0] for manifest in manifests))
        self.assertEqual(len(manifests[0]['agents']), 5)
        self.assertEqual(len(manifests[0]['mcp_servers']), 1)
        self.assertEqual(len(manifests[0]['providers']), 1)
        policy = json.loads((self.identity.parent / 'ce-config.json').read_text())
        self.assertIn('NOA_INGRESS', [rule['id'] for rule in policy['rules']])

    def test_noa_legacy_complete_identity_is_verified_without_new_registration(self):
        from tests.demos.test_deployment_identity_provision import ManagementFixture
        module = noa_cli.provisioner()
        fixture = ManagementFixture()
        bootstrap = json.loads((noa_cli.DEMO / 'config/bootstrap.json').read_text())
        legacy_policy = noa_cli.DEMO / 'config/migrations/receipt-v2-ce-template.json'
        import hashlib
        self.assertEqual(hashlib.sha256(legacy_policy.read_bytes()).hexdigest(),
                         'a703d75a9880b0e4aa1b50344adc8a2a8a19efedc67ebc93d6d5d4f5129692e5')
        module.provision(fixture, bootstrap, 'demo', self.identity.parent, timeout=0, cfn_name='fixture',
                         ce_template_path=legacy_policy)
        old_policy = (self.identity.parent / 'ce-config.json').read_bytes()
        before = self.identity.read_bytes()
        with patch.object(noa_cli, 'require_installed'), patch.object(noa_cli, 'action') as action:
            with self.assertRaisesRegex(ValueError, 'different inputs'):
                noa_cli.register(self.owner, management_url=fixture.base, cfn_name='another-cfn')
            self.assertEqual((self.identity.parent / 'ce-config.json').read_bytes(), old_policy)
            result = noa_cli.register(self.owner, management_url=fixture.base, cfn_name='fixture')
            self.assertTrue(result['legacy_identity_verified'])
            self.assertNotEqual((self.identity.parent / 'ce-config.json').read_bytes(), old_policy)
            self.assertEqual(noa_cli.register(self.owner, management_url=fixture.base, cfn_name='fixture'), result)
            action.assert_not_called()
            receipt = self.identity.parent / 'provisioning-receipt.json'
            record = json.loads(receipt.read_text())
            record['state'] = 'creation_pending'
            receipt.write_text(json.dumps(record))
            with self.assertRaisesRegex(ValueError, 'Legacy NOA registration is incomplete'):
                noa_cli.register(self.owner, management_url=fixture.base, cfn_name='fixture')
            action.assert_not_called()
        self.assertEqual(self.identity.read_bytes(), before)

    def test_ce_scoped_overlay_matches_application_ce_contract(self):
        directory = ROOT / 'qualification/docker-compose/noa/compose'
        shared = yaml.safe_load((directory / 'compose.yaml').read_text())['services']['ioc-scale-cf-demo-ce']
        scoped = yaml.safe_load((directory / 'compose.ce.yaml').read_text())['services']['ioc-scale-cf-demo-ce']
        self.assertEqual(scoped, shared)

    def test_example_event_input_digest_recreates_exporter_before_ce(self):
        model = yaml.safe_load((ROOT / 'qualification/docker-compose/example-mas/compose/compose.platform.yaml').read_text())
        self.assertEqual(model['services']['event-exporter']['labels']['ioc.cisco.com/demo-event-input-digest'],
                         '${DEMO_CE_INPUT_DIGEST:-unconfigured}')


if __name__ == '__main__':
    unittest.main()
