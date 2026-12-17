# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""NOA trace readback follows the selected deployment instead of a global name."""
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
VERIFY = ROOT / 'qualification/docker-compose/noa/verification'
sys.path.insert(0, str(VERIFY))
SPEC = importlib.util.spec_from_file_location('noa_evidence_owner_test', VERIFY / 'evidence.py')
evidence = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(evidence)


class NoaEvidenceOwnerTest(unittest.TestCase):
    def test_response_verifier_loads_shared_audit_reader(self):
        script = 'import responses, audit; assert responses.recent_records is audit.recent_records'
        subprocess.run([sys.executable, '-c', script], cwd=VERIFY, check=True)

    def test_default_readback_selects_clickhouse_from_current_project(self):
        with patch.dict(os.environ, {}, clear=True), \
                patch.object(evidence, 'container_for_service', return_value='owned-clickhouse') as select, \
                patch.object(evidence.subprocess, 'check_output', return_value='{"TraceId":"trace-a"}\n') as execute:
            self.assertEqual(evidence.session_trace_ids('session-1'), ['trace-a'])
        select.assert_called_once_with('clickhouse-server')
        self.assertEqual(execute.call_args.args[0][:3], ['docker', 'exec', 'owned-clickhouse'])

    def test_explicit_readback_override_is_preserved(self):
        with patch.dict(os.environ, {'OXP_CLICKHOUSE_CONTAINER': 'selected-clickhouse'}, clear=True), \
                patch.object(evidence, 'container_for_service') as select, \
                patch.object(evidence.subprocess, 'check_output', return_value='') as execute:
            self.assertEqual(evidence.session_trace_ids('session-1'), [])
        select.assert_not_called()
        self.assertEqual(execute.call_args.args[0][:3], ['docker', 'exec', 'selected-clickhouse'])
