# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import copy
from datetime import datetime, timedelta, timezone
import hashlib
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.config import Config, initialize
from ioc_proxy_cli.interactive import wizard
from ioc_proxy_cli.operations import proxy_values, readiness


class KubernetesOpenShellTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.data = {'schema_version': 1, 'name': 'travel', 'infra': 'kubernetes', 'adapter': 'openshell',
                     'platform': {'mode': 'external', 'cf_address': 'cfn:9003'},
                     'mas': {'mode': 'existing'}, 'ce': {'mode': 'none'},
                     'proxy': {'values_file': 'values.yaml'},
                     'kubernetes': {'context': 'test', 'namespace': 'agents'}}
        self.config = Config(self.root / 'setup.yaml', self.data)
        self.identity = {'workspace': 'default', 'mas_id': 'mas-1', 'workloads': [
            {'workload_ref': 'kubernetes:agents/Deployment:planner', 'kind': 'agent', 'agent_id': 'agent-1'},
            {'workload_ref': 'kubernetes:agents/Deployment:tools', 'kind': 'mcp_server', 'mcp_server_id': 'mcp-1'}]}
        canonical = b'{"workspace":"default","mas_id":"mas-1","workloads":[{"workload_ref":"kubernetes:agents/Deployment:planner","kind":"agent","agent_id":"agent-1"},{"workload_ref":"kubernetes:agents/Deployment:tools","kind":"mcp_server","mcp_server_id":"mcp-1"}]}'
        self.source = {'metadata': {'name': 'travel-identities', 'uid': 'source-1'},
                       'data': {'adapter': 'openshell', 'namespace': 'agents', 'identity.yaml': yaml.safe_dump(self.identity)}}
        name = 'ioc-openshell-' + hashlib.sha256(b'travel|agents|travel-identities').hexdigest()[:18]
        self.binding = {'metadata': {'name': name, 'namespace': 'agents', 'uid': 'binding-1', 'generation': 2,
                                     'labels': {'ioc.cisco.com/binding': name},
                                     'annotations': {'ioc.cisco.com/identity-source': 'travel-identities', 'ioc.cisco.com/openshell-source': 'true'}},
                        'spec': {'masName': 'travel-identities', 'workloadName': 'travel-identities',
                                 'masUID': 'source-1', 'deploymentUID': 'source-1', 'masID': 'mas-1',
                                 'identityRevision': hashlib.sha256(canonical).hexdigest(), 'configurationHash': 'c' * 64},
                        'status': {'phase': 'Active', 'observedGeneration': 2,
                                   'desiredGeneration': 'c' * 64, 'appliedGeneration': 'c' * 64,
                                   'runtimeGate': {'revoked': False, 'generation': 'c' * 64, 'revision': 3,
                                                   'epoch': 'travel:binding-1', 'pods': {'middleware-uid': ['planner-0', 'tools-0']},
                                                   'expires_at': (datetime.now(timezone.utc) + timedelta(seconds=20)).isoformat()},
                                   'conditions': [{'type': 'Qualified', 'status': 'True', 'observedGeneration': 2}]}}

    def test_native_wait_defaults_preserve_explicit_timeouts(self):
        self.assertEqual(self.config.proxy_timeout, 600)
        self.data['adapter'] = 'envoy'
        self.assertEqual(self.config.proxy_timeout, 300)
        self.data['proxy']['timeout'] = 45
        self.assertEqual(self.config.proxy_timeout, 45)
        self.data['adapter'] = 'openshell'
        self.assertEqual(self.config.proxy_timeout, 45)

    def test_kubernetes_generic_configuration_is_supported(self):
        self.config.validate()

    def test_starter_requires_explicit_cluster_qualification_and_image_inputs(self):
        initialize(self.config.path, 'openshell', 'kubernetes')
        config = Config.load(self.config.path)
        values = yaml.safe_load(config.resolve(config.data['proxy']['values_file']).read_text())
        self.assertEqual(values['openshell'], {'enabled': True, 'cniQualified': False, 'agentSandboxInstalled': False})
        self.assertEqual(values['operator']['runtime']['OPENSHELL_CLIENT_IMAGE'], '')
        self.assertEqual(values['operator']['runtime']['OPENSHELL_MIDDLEWARE_IMAGE'], '')
        self.assertNotIn('runtime', values)

    def test_wizard_offers_kubernetes_for_openshell(self):
        seen = {}
        def select(message, choices):
            seen[message] = dict(choices)
            return 'kubernetes'
        options = {'name': 'travel', 'adapter': 'openshell',
                   'platform': 'external', 'mas': 'existing', 'ce': 'none',
                   'cluster_provider': 'existing', 'context': 'test'}
        with patch('ioc_proxy_cli.interactive.choose', side_effect=select):
            result = wizard(options)
        self.assertIn('kubernetes', seen['Where will it run?'])
        self.assertEqual(result['infra'], 'kubernetes')

    def test_values_enable_native_resources_without_claiming_qualification(self):
        (self.root / 'values.yaml').write_text('openshell: {cniQualified: false, agentSandboxInstalled: false}\noperator: {runtime: {OPENSHELL_CLIENT_IMAGE: client@sha256:abc}}\n')
        result = proxy_values(self.config, self.identity)
        self.assertEqual(result['openshell'], {'enabled': True, 'cniQualified': False, 'agentSandboxInstalled': False})
        self.assertEqual(result['operator']['runtime']['OPENSHELL_CLIENT_IMAGE'], 'client@sha256:abc')
        supplied = yaml.safe_load(result['operator']['identities']['travel-identities']['identity'])
        self.assertEqual(supplied, self.identity)

    def test_one_source_binding_qualifies_multiple_workloads(self):
        self.assertTrue(readiness(self.config, self.source, [self.binding], self.identity))
        self.assertFalse(readiness(self.config, self.source, [], self.identity))
        self.assertFalse(readiness(self.config, self.source, [self.binding, self.binding], self.identity))

    def test_per_workload_bindings_do_not_qualify_openshell(self):
        rows = []
        for name in ('planner', 'tools'):
            row = copy.deepcopy(self.binding)
            row['spec']['workloadName'] = name
            rows.append(row)
        self.assertFalse(readiness(self.config, self.source, rows, self.identity))

    def test_retired_bindings_from_an_earlier_adapter_do_not_block_activation(self):
        historical = {'metadata': {'name': 'prior-envoy'}, 'spec': {'masUID': 'source-1', 'workloadName': 'planner'},
                      'status': {'phase': 'Retired', 'runtimeGate': {'revoked': True}}}
        self.assertTrue(readiness(self.config, self.source, [historical, self.binding], self.identity))
        for key, value in [('phase', 'Active'), ('runtimeGate', {'revoked': False}), ('runtimeGate', {})]:
            row = copy.deepcopy(historical)
            row['status'][key] = value
            with self.subTest(key=key, value=value):
                self.assertFalse(readiness(self.config, self.source, [row, self.binding], self.identity))

    def test_stale_malformed_and_revoked_binding_observations_are_not_ready(self):
        changes = [
            ('metadata', 'deletionTimestamp', '2026-11-18T00:00:00Z'),
            ('metadata', 'name', 'another-binding'), ('metadata', 'namespace', 'foreign'),
            ('metadata', 'labels', {}), ('metadata', 'annotations', {}),
            ('spec', 'deploymentUID', 'stale'), ('spec', 'masUID', 'stale'),
            ('spec', 'identityRevision', 'stale'), ('spec', 'configurationHash', 'pending'),
            ('status', 'observedGeneration', 1), ('status', 'appliedGeneration', 'stale'),
            ('status', 'conditions', [{'type': 'Qualified', 'status': 'True', 'observedGeneration': 1}]),
            ('status', 'runtimeGate', None), ('status', 'conditions', [None]),
        ]
        for section, key, value in changes:
            row = copy.deepcopy(self.binding)
            row[section][key] = value
            with self.subTest(section=section, key=key):
                self.assertFalse(readiness(self.config, self.source, [row], self.identity))
        for key, value in [('revoked', True), ('revision', 0), ('revision', True), ('epoch', 'foreign'),
                           ('pods', {}), ('pods', {'middleware-uid': []}), ('generation', 'stale'),
                           ('pods', {'middleware-uid': ['planner-0']}),
                           ('pods', {'middleware-uid': ['planner-0', 'tools-0', 'foreign-0']}),
                           ('pods', {'middleware-uid': ['planner-0', 'tools-0', 'tools-0']}),
                           ('expires_at', '2000-01-01T00:00:00Z'), ('expires_at', '2030-01-01T00:00:00'),
                           ('expires_at', 42)]:
            row = copy.deepcopy(self.binding)
            row['status']['runtimeGate'][key] = value
            with self.subTest(gate=key, value=value):
                self.assertFalse(readiness(self.config, self.source, [row], self.identity))

    def test_retirement_waits_for_native_cleanup_after_gate_revocation(self):
        source = copy.deepcopy(self.source)
        source['data']['identity.yaml'] = yaml.safe_dump(dict(self.identity, workloads=[]))
        row = copy.deepcopy(self.binding)
        row['status'].update(phase='Retired')
        row['status']['runtimeGate'].update(revoked=True, pods={})
        self.assertFalse(readiness(self.config, source, [row], self.identity, retire=True))
        row['status']['conditions'] = [
            {'type': kind, 'status': 'False', 'reason': 'OpenShellNativeResourcesRetired', 'observedGeneration': 2}
            for kind in ('Qualified', 'ProxyReady')]
        self.assertTrue(readiness(self.config, source, [row], self.identity, retire=True))
        del row['status']['runtimeGate']['revoked']
        self.assertFalse(readiness(self.config, source, [row], self.identity, retire=True))

    def test_malformed_source_and_rows_are_not_ready(self):
        for source, rows in [(None, [self.binding]), (self.source, [None]), (self.source, {})]:
            with self.subTest(source=source, rows=rows):
                self.assertFalse(readiness(self.config, source, rows, self.identity))


if __name__ == '__main__':
    unittest.main()
