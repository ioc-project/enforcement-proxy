# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Qualification inputs select real canonical MCP integrations and isolate MAS."""
import importlib.util
import json
from pathlib import Path
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts/integration'))
try:
    spec = importlib.util.spec_from_file_location('canonical_mcp_qualification', ROOT / 'scripts/integration/canonical_mcp_e2e.py')
    driver = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(driver)
finally:
    sys.path.pop(0)


class CanonicalMCPInputsTests(unittest.TestCase):
    def test_two_mas_share_only_supervisor_and_keep_explicit_distinct_canonical_ids(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            images = {'app': 'qualified-app:test', 'operator': 'qualified-operator:test',
                      'host': 'qualified-shadi:test', 'verifier': 'qualified-verifier:test', 'mcp': 'qualified-mcp:test'}
            first = driver.Installation(root, root / 'state', 'one', 'shadi', images, root)
            second = driver.Installation(root, root / 'state', 'two', 'shadi', images, root)
            self.assertNotEqual(first.project, second.project)
            self.assertNotEqual(first.identities['mas_id'], second.identities['mas_id'])
            self.assertEqual(first.environment['RUNTIME_STATE_DIRECTORY'], second.environment['RUNTIME_STATE_DIRECTORY'])
            for installation in (first, second):
                artifact = json.loads(installation.identity_file.read_text())
                tools = next(value for value in artifact['workloads'] if value['kind'] == 'mcp_server')
                self.assertNotEqual(tools['mcp_server_id'], 'tools')
                self.assertEqual(artifact['workspace'], 'default')
                self.assertEqual(installation.application['services']['caller-native']['environment']['MCP_ROLE'], 'client')
                self.assertEqual(installation.application['services']['tools-native']['environment']['MCP_ROLE'], 'server')
                self.assertNotIn('SHADI_IDENTITY_BINARY', installation.environment)
                self.assertEqual(installation.environment['CF_ENFORCEMENT_ADDRESS'], 'fixture:50051')
                self.assertEqual(installation.environment['AUDIT_QUEUE_CAPACITY'], '256')
                self.assertFalse(any(key.startswith(('AUDIT_JOURNAL_', 'BFF_', 'DB_')) or key in ('AUDIT_PERSISTENCE_MODE', 'MEDIATION_CORE_IMAGE', 'JOURNAL_TLS_DIRECTORY') for key in installation.environment))
                self.assertNotIn('mediation-core', installation.application['services'])
                self.assertNotIn('postgres', installation.application['services'])

    def test_partial_mcp_removal_keeps_supported_a2a_context_and_retires_native_recipes(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            images = {'app': 'qualified-app:test', 'operator': 'qualified-operator:test',
                      'host': 'qualified-shadi:test', 'verifier': 'qualified-verifier:test', 'mcp': 'qualified-mcp:test'}
            installation = driver.Installation(root, root / 'state', 'one', 'shadi', images, root)
            installation.remove_mcp()
            self.assertEqual(len(installation.identities['workloads']), 2)
            self.assertNotIn('tools', installation.application['services'])
            self.assertNotIn('caller-native', installation.application['services'])
            self.assertNotIn('tools-native', installation.application['services'])
            caller = installation.application['services']['caller']
            self.assertIn('A2A_HTTP_URLS', caller['environment'])
            self.assertNotIn('MCP_NATIVE_SOCKET', caller['environment'])
            self.assertNotIn('MCP_SERVER_URL', caller['environment'])
