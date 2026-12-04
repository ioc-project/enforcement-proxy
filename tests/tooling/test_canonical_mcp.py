# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Qualification inputs select real canonical MCP integrations and isolate MAS."""
import importlib.util
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts/integration'))
try:
    spec = importlib.util.spec_from_file_location('canonical_mcp_qualification', ROOT / 'scripts/integration/canonical_mcp_e2e.py')
    driver = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(driver)
    import canonical_controller_e2e as controller
finally:
    sys.path.pop(0)


class CanonicalMCPInputsTests(unittest.TestCase):
    def test_cleanup_removes_only_empty_networks_owned_by_the_test_project(self):
        project = 'ioc-mcp-alpha-test'
        networks = {
            'empty': {'Labels': {'com.docker.compose.project': project}, 'Containers': {}},
            'busy': {'Labels': {'com.docker.compose.project': project}, 'Containers': {'live': {}}},
            'foreign': {'Labels': {'com.docker.compose.project': 'another-project'}, 'Containers': {}},
        }
        def command(*args):
            if args[:2] == ('network', 'ls'):
                return '\n'.join(networks)
            if args[:2] == ('network', 'inspect'):
                return json.dumps(networks[args[-1]])
            self.assertEqual(args, ('network', 'rm', 'empty'))
            return 'empty'
        with patch.object(controller, 'docker', side_effect=command) as docker:
            controller.remove_test_networks(project)
        self.assertEqual([call.args for call in docker.call_args_list if call.args[:2] == ('network', 'rm')],
                         [('network', 'rm', 'empty')])

    def test_cleanup_rejects_non_test_projects_before_accessing_docker(self):
        with patch.object(controller, 'docker') as docker:
            with self.assertRaisesRegex(ValueError, 'disposable qualification project'):
                controller.remove_test_networks('ioc-scale-cf-deployment')
        docker.assert_not_called()

    def test_two_mas_share_only_supervisor_and_keep_explicit_distinct_canonical_ids(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            images = {'app': 'qualified-app:test', 'operator': 'qualified-operator:test',
                      'sidecar': 'qualified-sidecar:test', 'wasm': 'qualified-wasm:test'}
            first = driver.Installation(root, root / 'state', 'one', 'envoy', images, root)
            second = driver.Installation(root, root / 'state', 'two', 'envoy', images, root)
            self.assertNotEqual(first.project, second.project)
            self.assertNotEqual(first.identities['mas_id'], second.identities['mas_id'])
            self.assertEqual(first.environment['RUNTIME_STATE_DIRECTORY'], second.environment['RUNTIME_STATE_DIRECTORY'])
            for installation in (first, second):
                artifact = json.loads(installation.identity_file.read_text())
                tools = next(value for value in artifact['workloads'] if value['kind'] == 'mcp_server')
                self.assertNotEqual(tools['mcp_server_id'], 'tools')
                self.assertEqual(artifact['workspace'], 'default')
                self.assertEqual(installation.application['services']['caller']['environment']['MCP_SERVER_URL'], 'http://tools:8080/mcp')
                self.assertEqual(installation.environment['SIDECAR_IMAGE'], images['sidecar'])
                self.assertEqual(installation.environment['TRACEPARENT_WASM_IMAGE'], images['wasm'])
                self.assertEqual(installation.environment['CF_ENFORCEMENT_ADDRESS'], 'fixture:50051')
                self.assertEqual(installation.environment['AUDIT_QUEUE_CAPACITY'], '256')
                self.assertFalse(any(key.startswith(('AUDIT_JOURNAL_', 'BFF_', 'DB_')) or key in ('AUDIT_PERSISTENCE_MODE', 'MEDIATION_CORE_IMAGE', 'JOURNAL_TLS_DIRECTORY') for key in installation.environment))
                self.assertNotIn('mediation-core', installation.application['services'])
                self.assertNotIn('postgres', installation.application['services'])

    def test_partial_mcp_removal_keeps_supported_a2a_context(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            images = {'app': 'qualified-app:test', 'operator': 'qualified-operator:test',
                      'sidecar': 'qualified-sidecar:test', 'wasm': 'qualified-wasm:test'}
            installation = driver.Installation(root, root / 'state', 'one', 'envoy', images, root)
            installation.remove_mcp()
            self.assertEqual(len(installation.identities['workloads']), 2)
            self.assertNotIn('tools', installation.application['services'])
            caller = installation.application['services']['caller']
            self.assertIn('A2A_HTTP_URLS', caller['environment'])
            self.assertNotIn('MCP_SERVER_URL', caller['environment'])
