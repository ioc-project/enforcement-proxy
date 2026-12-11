# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""MAS compatibility is a local configuration check, never a live qualification."""
from copy import deepcopy
from pathlib import Path
import json
import os
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import yaml
from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config


class CompatibilityTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.identity = {'workspace': 'default', 'mas_id': 'registered', 'workloads': [
            {'workload_ref': 'compose:travel/service:planner', 'kind': 'agent', 'agent_id': 'planner-id'},
            {'workload_ref': 'compose:travel/service:tools', 'kind': 'mcp_server', 'mcp_server_id': 'tools-id'}]}
        (self.root / 'identities.yaml').write_text(yaml.safe_dump(self.identity))
        self.config = Config(self.root / 'setup.yaml', {'schema_version': 1, 'name': 'travel',
            'adapter': 'envoy', 'infra': 'docker-compose', 'platform': {'mode': 'external'},
            'mas': {'mode': 'existing', 'identity_file': 'identities.yaml'}, 'ce': {'mode': 'none'},
            'proxy': {'project': 'travel', 'application_files': ['rendered.yaml']}})
        self.model = {'name': 'travel', 'services': {
            'planner': {'image': 'planner:qualified', 'healthcheck': {'test': ['CMD', '/ready']},
                        'environment': {'MCP_SERVER_URL': 'http://tools:8000/mcp', 'API_KEY': 'secret-marker'}},
            'tools': {'image': 'tools:qualified', 'healthcheck': {'test': ['CMD', '/ready']}}}}

    def report(self):
        (self.root / 'rendered.yaml').write_text(yaml.safe_dump(self.model))
        return Setup(self.config).run('compatibility')

    def blocked(self, report):
        return {c['code'] for c in report['checks'] if c['status'] == 'blocked'}

    def test_reports_declared_edges_without_claiming_application_or_live_qualification(self):
        report = self.report()
        self.assertEqual(report['status'], 'needs-verification')
        self.assertFalse(self.blocked(report))
        self.assertEqual(report['coverage'], [{'workload_ref': 'compose:travel/service:planner',
            'setting': 'MCP_SERVER_URL', 'protocol': 'mcp', 'operation': 'tools/call'}])
        unknown = {c['code'] for c in report['checks'] if c['status'] == 'unknown'}
        self.assertTrue({'activity_metadata', 'decision_evidence', 'client_tls', 'runtime_qualification'} <= unknown)
        self.assertNotIn('secret-marker', json.dumps(report))
        self.assertFalse(self.config.state.exists())

    def test_missing_member_and_undeclared_destination_are_blockers(self):
        del self.model['services']['tools']
        self.assertIn('workload_missing', self.blocked(self.report()))
        self.model['services']['planner']['environment']['MCP_SERVER_URL'] = 'http://foreign:8000/mcp'
        self.assertIn('destination_unmapped', self.blocked(self.report()))

    def test_compose_destination_preserves_native_service_name_case(self):
        for adapter in ('envoy', 'openshell'):
            self.config.data['adapter'] = adapter
            self.identity['workloads'][1]['workload_ref'] = 'compose:travel/service:Tools'
            (self.root / 'identities.yaml').write_text(yaml.safe_dump(self.identity))
            self.model['services']['Tools'] = self.model['services'].pop('tools', self.model['services'].get('Tools'))
            self.model['services']['planner']['environment']['MCP_SERVER_URL'] = 'http://Tools:8000/mcp'
            self.assertFalse(self.blocked(self.report()))

    def test_no_declared_supported_traffic_does_not_mean_compatible(self):
        self.model['services']['planner']['environment'] = {'ANTHROPIC_API_KEY': 'secret-marker'}
        self.assertIn('no_supported_connections', self.blocked(self.report()))

    def test_openshell_rejects_mounts_before_starting_any_services(self):
        self.config.data['adapter'] = 'openshell'
        self.model['services']['planner']['volumes'] = ['documents:/docs']
        self.assertIn('openshell_runtime_settings', self.blocked(self.report()))

    def test_registration_can_be_checked_before_canonical_ids_exist(self):
        self.config.data['mas'] = {'mode': 'register', 'registration_file': 'registration.yaml'}
        manifest = {'name': 'travel', 'agents': [{'key': 'planner', 'name': 'Planner',
            'workload_ref': 'compose:travel/service:planner'}], 'mcp_servers': [{'key': 'tools',
            'name': 'Tools', 'workload_ref': 'compose:travel/service:tools', 'transport': 'stdio',
            'config': {'command': 'tools'}}]}
        (self.root / 'registration.yaml').write_text(yaml.safe_dump(manifest))
        self.assertIn('mcp_transport', self.blocked(self.report()))
        self.assertFalse(self.config.state.exists())

    def test_url_errors_do_not_echo_credentials_or_query_values(self):
        for value in ('https://user:secret-marker@tools/mcp', 'http://tools/mcp?token=secret-marker', '${UNRESOLVED}'):
            self.model['services']['planner']['environment']['MCP_SERVER_URL'] = value
            report = self.report()
            self.assertIn('connection_url', self.blocked(report))
            self.assertNotIn('secret-marker', json.dumps(report))

    def test_provider_requires_an_explicit_canonical_mapping(self):
        self.model['services']['planner']['environment']['OPENAI_BASE_URL'] = 'https://model.test/v1'
        self.assertIn('provider_unmapped', self.blocked(self.report()))

    def test_cli_returns_structured_blockers_and_nonzero_status_without_writes(self):
        self.model['services']['planner']['environment'] = {}
        self.report()
        self.config.path.write_text(yaml.safe_dump(self.config.data))
        result = subprocess.run([sys.executable, '-m', 'ioc_proxy_cli', '--json', '--config',
            str(self.config.path), 'compatibility'], text=True, capture_output=True)
        self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
        envelope = json.loads(result.stdout)
        self.assertTrue(envelope['ok'])
        self.assertEqual(envelope['data']['status'], 'blocked')
        self.assertEqual(result.stderr, '')
        self.assertFalse(self.config.state.exists())

    def test_compose_overrides_and_env_files_are_resolved_without_a_daemon(self):
        self.config.data['proxy'].pop('application_files')
        self.config.data['proxy'].update(compose_files=['compose.yaml', 'override.yaml'], env_file='runtime.env')
        self.model['services']['planner']['environment']['MCP_SERVER_URL'] = '${TOOLS_URL}'
        (self.root / 'compose.yaml').write_text(yaml.safe_dump(self.model))
        (self.root / 'runtime.env').write_text('TOOLS_URL=http://tools:8000/mcp\n')
        (self.root / 'override.yaml').write_text('services: {planner: {environment: {API_KEY: secret-marker}}}\n')
        with patch.dict(os.environ, {'COMPOSE_FILE': '/foreign/compose.yaml', 'TOOLS_URL': 'http://foreign/mcp'}):
            report = Setup(self.config).run('compatibility')
        self.assertFalse(self.blocked(report))
        self.assertEqual(report['coverage'][0]['protocol'], 'mcp')
        self.assertNotIn('secret-marker', json.dumps(report))
        (self.root / 'override.yaml').write_text('services: {planner: {environment: {MCP_SERVER_URL: "http://foreign/mcp"}}}\n')
        self.assertIn('destination_unmapped', self.blocked(Setup(self.config).run('compatibility')))

    def test_unresolved_host_interpolation_is_not_reported_as_model_coverage(self):
        self.model['services']['planner']['environment']['OPENAI_BASE_URL'] = 'https://${MODEL_HOST}/v1'
        self.assertIn('connection_url', self.blocked(self.report()))

    def test_enrollment_stops_before_state_or_remote_operations_on_known_blockers(self):
        from ioc_proxy_cli.errors import SetupError
        del self.model['services']['tools']
        self.report()
        (self.root / 'runtime.env').write_text('')
        (self.root / 'compose.yaml').write_text('services: {}\n')
        self.config.data['proxy'].update(env_file='runtime.env', compose_files=['compose.yaml'])
        self.config.data['platform']['cf_address'] = 'cfn:9003'
        with patch('ioc_proxy_cli.operations.execute', side_effect=AssertionError('native mutation')):
            with self.assertRaisesRegex(SetupError, 'compatibility'):
                Setup(self.config).run('up')
        self.assertFalse(self.config.state.exists())

    def test_native_identity_projection_matches_physical_openshell_services(self):
        self.config.data['adapter'] = 'openshell'
        self.config.data['proxy']['native_environment_file'] = 'runtime.env'
        projection = {'compose:travel/service:planner': 'compose:travel/service:physical-planner',
                      'compose:travel/service:tools': 'compose:travel/service:tools'}
        (self.root / 'runtime.env').write_text('RUNTIME_IDENTITY_PROJECTION=' + json.dumps(projection) + '\n')
        self.model['services']['physical-planner'] = self.model['services'].pop('planner')
        self.assertFalse(self.blocked(self.report()))

    def test_partial_or_envoy_projection_is_rejected(self):
        from ioc_proxy_cli.errors import SetupError
        self.config.data['proxy']['native_environment_file'] = 'runtime.env'
        (self.root / 'runtime.env').write_text('RUNTIME_IDENTITY_PROJECTION={"compose:travel/service:planner":"compose:travel/service:other"}\n')
        for adapter in ('envoy', 'openshell'):
            self.config.data['adapter'] = adapter
            with self.assertRaisesRegex(SetupError, 'projection'):
                self.report()

    def test_openshell_requires_plain_http_for_local_destinations(self):
        self.config.data['adapter'] = 'openshell'
        self.model['services']['planner']['environment']['MCP_SERVER_URL'] = 'https://tools:8000/mcp'
        self.assertIn('local_tls', self.blocked(self.report()))

    def test_envoy_does_not_count_mcp_server_as_a_business_source(self):
        self.model['services']['planner']['environment'] = {}
        self.model['services']['tools']['environment'] = {'MCP_SERVER_URL': 'http://tools:8000/mcp'}
        report = self.report()
        self.assertEqual(report['coverage'], [])
        self.assertIn('no_supported_connections', self.blocked(report))

    def test_empty_optional_a2a_map_does_not_block_a_valid_mcp_integration(self):
        self.model['services']['planner']['environment']['A2A_HTTP_URLS'] = '{}'
        self.assertFalse(self.blocked(self.report()))

    def test_explicit_empty_kubernetes_list_reports_missing_workloads(self):
        self.config.data.update(infra='kubernetes', kubernetes={'namespace': 'travel'})
        ids = deepcopy(self.identity)
        for member, name in zip(ids['workloads'], ('planner', 'tools')):
            member['workload_ref'] = 'kubernetes:travel/Deployment:' + name
        (self.root / 'identities.yaml').write_text(yaml.safe_dump(ids))
        self.model = {'apiVersion': 'v1', 'kind': 'List', 'items': []}
        self.assertIn('workload_missing', self.blocked(self.report()))

    def test_default_dotenv_and_secondary_environment_precedence_match_native_compose(self):
        self.config.data['proxy'].pop('application_files')
        self.config.data['proxy'].update(compose_files=['compose.yaml'], env_file='runtime.env')
        self.model['services']['planner']['environment']['MCP_SERVER_URL'] = '${TOOLS_URL:-}'
        (self.root / 'compose.yaml').write_text(yaml.safe_dump(self.model))
        (self.root / '.env').write_text('TOOLS_URL=http://tools:8000/mcp\n')
        (self.root / 'runtime.env').write_text('')
        with patch.dict(os.environ, {}, clear=True):
            # Keep PATH for the real local renderer, but no caller configuration.
            with patch.dict(os.environ, {'PATH': os.defpath + ':/usr/local/bin:/opt/homebrew/bin'}):
                self.assertFalse(self.blocked(Setup(self.config).compatibility()))
        (self.root / 'runtime.env').write_text('COMPOSE_ENV_FILES=secondary.env\n')
        (self.root / 'secondary.env').write_text('TOOLS_URL=http://tools:8000/mcp\n')
        with patch.dict(os.environ, {'TOOLS_URL': 'http://foreign:8000/mcp'}):
            self.assertIn('destination_unmapped', self.blocked(Setup(self.config).compatibility()))

    def test_kubernetes_manifests_and_valuefrom_remain_local_and_unverified(self):
        self.config.data.update(infra='kubernetes', kubernetes={'namespace': 'travel'})
        ids = deepcopy(self.identity)
        for member, name in zip(ids['workloads'], ('planner', 'tools')):
            member['workload_ref'] = 'kubernetes:travel/Deployment:' + name
        (self.root / 'identities.yaml').write_text(yaml.safe_dump(ids))
        self.model = {'apiVersion': 'v1', 'kind': 'List', 'items': [
            {'kind': 'Deployment', 'metadata': {'name': name, 'namespace': 'travel'},
             'spec': {'template': {'spec': {'containers': [{'name': name, 'image': name + ':1',
                'readinessProbe': {'httpGet': {'path': '/ready', 'port': 8000}},
                'env': [{'name': 'MCP_SERVER_URL', 'valueFrom': {'secretKeyRef': {'name': 'owner', 'key': 'url'}}}]
                       if name == 'planner' else []}]}}}} for name in ('planner', 'tools')]}
        report = self.report()
        self.assertNotIn('workload_missing', self.blocked(report))
        self.assertEqual(report['status'], 'needs-verification')
        self.assertIn('connection_unresolved', {c['code'] for c in report['checks']})

    def test_absent_kubernetes_manifests_are_unknown_and_do_not_contact_cluster(self):
        self.config.data.update(infra='kubernetes', kubernetes={'namespace': 'travel'})
        self.config.data['proxy'].pop('application_files')
        ids = deepcopy(self.identity)
        for member, name in zip(ids['workloads'], ('planner', 'tools')):
            member['workload_ref'] = 'kubernetes:travel/Deployment:' + name
        (self.root / 'identities.yaml').write_text(yaml.safe_dump(ids))
        with patch('ioc_proxy_cli.operations.execute', side_effect=AssertionError('must stay offline')):
            report = Setup(self.config).run('compatibility')
        self.assertEqual(report['status'], 'needs-verification')
        self.assertIn('application_inputs', {c['code'] for c in report['checks']})

    def test_compatibility_api_rejects_dry_run_before_reading_or_rendering_inputs(self):
        from ioc_proxy_cli.errors import SetupError
        with patch('ioc_proxy_cli.operations.execute', side_effect=AssertionError('must not render')):
            with self.assertRaisesRegex(SetupError, 'unsupported plan action'):
                Setup(self.config).run('compatibility', dry_run=True)

    def kubernetes_input(self, model):
        self.config.data.update(infra='kubernetes', kubernetes={'namespace': 'travel'})
        ids = deepcopy(self.identity)
        for member, name in zip(ids['workloads'], ('planner', 'tools')):
            member['workload_ref'] = 'kubernetes:travel/Deployment:' + name
        (self.root / 'identities.yaml').write_text(yaml.safe_dump(ids))
        self.model = model

    def kubernetes_deployments(self):
        self.kubernetes_input({'kind': 'List', 'items': [
            {'kind': 'Deployment', 'metadata': {'name': name, 'namespace': 'travel'},
             'spec': {'selector': {'matchLabels': {'app': name}},
                      'template': {'metadata': {'labels': {'app': name}}, 'spec': {'containers': [
                          {'name': name, 'image': name + '@sha256:' + 'a' * 64,
                           'command': ['/app/start'], 'readinessProbe': {'exec': {'command': ['/ready']}},
                           'env': [{'name': 'MCP_SERVER_URL', 'value': 'http://tools:8000/mcp'}]
                                  if name == 'planner' else []}]}}}}
            for name in ('planner', 'tools')]})

    def test_kubernetes_rejects_workload_kinds_the_native_controllers_cannot_select(self):
        for kind in ('StatefulSet', 'DaemonSet'):
            self.kubernetes_deployments()
            ids = deepcopy(self.identity)
            for member, obj in zip(ids['workloads'], self.model['items']):
                member['workload_ref'] = 'kubernetes:travel/' + kind + ':' + obj['metadata']['name']
                obj['kind'] = kind
            (self.root / 'identities.yaml').write_text(yaml.safe_dump(ids))
            self.assertIn('workload_kind', self.blocked(self.report()))

    def test_kubernetes_envoy_rejects_opaque_https_and_accepts_inspected_provider_http(self):
        self.kubernetes_deployments()
        ids = yaml.safe_load((self.root / 'identities.yaml').read_text())
        ids['external_destinations'] = [{'setting': 'OPENAI_BASE_URL', 'agent_id': 'provider'}]
        (self.root / 'identities.yaml').write_text(yaml.safe_dump(ids))
        template = self.model['items'][0]['spec']['template']
        template['spec']['containers'][0]['env'] = [{'name': 'OPENAI_BASE_URL', 'value': 'https://model.test/v1'}]
        report = self.report()
        self.assertIn('opaque_tls', self.blocked(report))
        self.assertEqual(report['coverage'], [])
        template['spec']['containers'][0]['env'][0]['value'] = 'http://model.test/v1'
        template['metadata']['annotations'] = {'ioc.cisco.com/provider-tls-origination':
                                             '{"OPENAI_BASE_URL":"https://model.test/v1"}'}
        self.assertFalse(self.blocked(self.report()))

    def test_openshell_kubernetes_rejects_static_native_admission_blockers(self):
        self.config.data['adapter'] = 'openshell'
        for section, change in (
                ('pod', {'hostNetwork': True}), ('pod', {'volumes': [{'name': 'data'}]}),
                ('pod', {'nodeSelector': {'pool': 'special'}}),
                ('container', {'image': 'app:latest'}), ('container', {'command': []}),
                ('container', {'readinessProbe': {'httpGet': {'path': '/ready', 'port': 8000}}}),
                ('container', {'securityContext': {'privileged': True}}),
                ('container', {'resources': {'requests': {'cpu': '1'}}})):
            with self.subTest(change=change):
                self.kubernetes_deployments()
                pod = self.model['items'][0]['spec']['template']['spec']
                (pod if section == 'pod' else pod['containers'][0]).update(change)
                self.assertIn('openshell_runtime_settings', self.blocked(self.report()))
        self.kubernetes_deployments()
        self.assertFalse(self.blocked(self.report()))

    def test_kubernetes_expands_explicit_environment_in_order_without_resolving_secrets(self):
        self.config.data['adapter'] = 'openshell'
        self.kubernetes_deployments()
        ids = yaml.safe_load((self.root / 'identities.yaml').read_text())
        ids['external_destinations'] = [{'setting': 'OPENAI_BASE_URL', 'agent_id': 'provider'}]
        (self.root / 'identities.yaml').write_text(yaml.safe_dump(ids))
        container = self.model['items'][0]['spec']['template']['spec']['containers'][0]
        container['env'] = [{'name': 'MODEL_HOST', 'value': 'model.test'},
                            {'name': 'OPENAI_BASE_URL', 'value': 'https://$(MODEL_HOST)/v1'}]
        self.assertFalse(self.blocked(self.report()))
        self.config.data['adapter'] = 'envoy'
        container['env'][1]['value'] = 'http://$(MODEL_HOST)/v1'
        self.assertIn('connection_url', self.blocked(self.report()))
        self.config.data['adapter'] = 'openshell'
        container['env'][0] = {'name': 'MODEL_HOST', 'valueFrom': {'secretKeyRef': {'name': 'model', 'key': 'host'}}}
        report = self.report()
        self.assertFalse(self.blocked(report))
        self.assertIn('connection_unresolved', {c['code'] for c in report['checks']})

    def test_duplicate_a2a_peer_keys_are_blocked_without_echoing_values(self):
        self.model['services']['planner']['environment']['A2A_HTTP_URLS'] = (
            '{"peer":"http://secret-marker:8000","peer":"http://planner:8000"}')
        report = self.report()
        self.assertIn('connection_url', self.blocked(report))
        self.assertNotIn('secret-marker', json.dumps(report))

    def test_openshell_compose_rejects_unsupported_publications_and_environment_values(self):
        self.config.data['adapter'] = 'openshell'
        planner = self.model['services']['planner']
        for port in ({'target': 8000, 'protocol': 'tcp', 'mode': 'ingress'},
                     {'target': 8000, 'published': '18000', 'host_ip': '127.0.0.1',
                      'protocol': 'udp', 'mode': 'ingress'}):
            with self.subTest(port=port):
                planner['ports'] = [port]
                self.assertIn('openshell_ports', self.blocked(self.report()))
        planner['ports'] = [{'target': 8000, 'published': '18000', 'host_ip': '127.0.0.1',
                             'protocol': 'tcp', 'mode': 'ingress'}]
        self.assertFalse(self.blocked(self.report()))
        for value in ('x' * 8193, 'é' * 4097, 'line\nline', 'bad\x00value'):
            planner['environment']['OWNER_SETTING'] = value
            self.assertIn('openshell_environment', self.blocked(self.report()))

    def test_malformed_workload_snapshot_keeps_a_sanitized_json_error(self):
        for template in (None, [], {'spec': None}, {'spec': {'containers': 'secret-marker'}}):
            with self.subTest(template=template):
                self.kubernetes_input({'kind': 'Deployment', 'metadata': {'name': 'planner'},
                                       'spec': {'template': template}})
                (self.root / 'rendered.yaml').write_text(yaml.safe_dump(self.model))
                self.config.path.write_text(yaml.safe_dump(self.config.data))
                result = subprocess.run([sys.executable, '-m', 'ioc_proxy_cli', '--json', '--config',
                    str(self.config.path), 'compatibility'], text=True, capture_output=True)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stderr, '')
                response = json.loads(result.stdout)
                self.assertEqual(response['error']['code'], 'compatibility_input')
                self.assertNotIn('secret-marker', result.stdout)

    def test_rendered_kubernetes_yaml_accepts_empty_helm_documents(self):
        self.kubernetes_input({'kind': 'List', 'items': []})
        (self.root / 'rendered.yaml').write_text('---\n# Empty Helm template\n---\nkind: List\nitems: []\n---\n')
        report = Setup(self.config).compatibility()
        self.assertIn('workload_missing', self.blocked(report))

    def test_openshell_rejects_static_settings_that_native_admission_cannot_support(self):
        self.config.data['adapter'] = 'openshell'
        original = deepcopy(self.model)
        for service, patch_value, code in (
                ('planner', {'privileged': True}, 'openshell_runtime_settings'),
                ('planner', {'cap_add': ['NET_ADMIN']}, 'openshell_runtime_settings'),
                ('planner', {'depends_on': {'database': {'condition': 'service_healthy'}}}, 'openshell_dependencies'),
                ('planner', {'depends_on': {'tools': {'condition': 'service_started'}}}, 'openshell_dependencies'),
                ('tools', {'deploy': {'replicas': 2}}, 'openshell_replicas'),
                ('planner', {'scale': 2, 'deploy': {'replicas': 3}}, 'openshell_replicas'),
                ('planner', {'networks': {'default': {'aliases': ['other']}}}, 'openshell_runtime_settings')):
            with self.subTest(service=service, value=patch_value):
                self.model = deepcopy(original)
                self.model['services'][service].update(patch_value)
                self.assertIn(code, self.blocked(self.report()))
        self.model = deepcopy(original)
        self.model['services']['planner']['environment']['MCP_CONTROL_URL'] = 'http://tools:8001/mcp'
        self.assertIn('mcp_control_url', self.blocked(self.report()))

    def test_openshell_keeps_native_cmd_shell_probe_and_healthy_sandbox_dependencies(self):
        self.config.data['adapter'] = 'openshell'
        self.model['services']['planner']['healthcheck']['test'] = ['CMD-SHELL', 'test -f /tmp/ready']
        self.model['services']['planner']['depends_on'] = {'tools': {'condition': 'service_healthy', 'required': True}}
        self.assertFalse(self.blocked(self.report()))


if __name__ == '__main__':
    unittest.main()
