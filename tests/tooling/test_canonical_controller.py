# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""The lifecycle driver must never treat stale/mismatched receipts as Active."""
from datetime import datetime, timedelta, timezone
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
    spec = importlib.util.spec_from_file_location('canonical_lifecycle', ROOT / 'scripts/integration/canonical_controller_e2e.py')
    driver = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(driver)
finally:
    sys.path.pop(0)


class CanonicalControllerReceiptTests(unittest.TestCase):
    def test_only_matching_fresh_nonrevoked_generation_is_active(self):
        for change in ('valid', 'phase', 'revoked', 'generation', 'epoch', 'expired'):
            with self.subTest(change=change), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                (root / 'control').mkdir()
                state = {'phase': 'Active', 'generation': 'one', 'epoch': 'epoch'}
                control = {'revoked': False, 'generation': 'one', 'epoch': 'epoch',
                           'expires_at': (datetime.now(timezone.utc) + timedelta(seconds=20)).isoformat()}
                if change == 'phase':
                    state['phase'] = 'Prepared'
                elif change == 'revoked':
                    control['revoked'] = True
                elif change in ('generation', 'epoch'):
                    control[change] = 'replacement'
                elif change == 'expired':
                    control['expires_at'] = '2000-01-01T00:00:00Z'
                (root / 'state.json').write_text(json.dumps(state))
                (root / 'control/control.json').write_text(json.dumps(control))
                self.assertEqual(driver.snapshot(root) is not None, change == 'valid')

    def test_missing_or_partial_receipt_is_inactive(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            self.assertIsNone(driver.snapshot(root))
            (root / 'state.json').write_text('{')
            self.assertIsNone(driver.snapshot(root))

    def test_owner_file_updates_are_private_atomic_literal_data(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / 'installation.env'
            driver.atomic_environment(path, {'RUNTIME_IMAGES': 'local', 'LITERAL': '$(false)'})
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertEqual(path.read_text(), 'RUNTIME_IMAGES=local\nLITERAL=$(false)\n')
            driver.atomic_environment(path, {'RUNTIME_IMAGES': 'pull'})
            self.assertEqual(path.read_text(), 'RUNTIME_IMAGES=pull\n')
            self.assertFalse(path.with_suffix('.pending.env').exists())

    def test_audit_qualification_uses_direct_cfn_delivery(self):
        class EnvironmentCaptured(Exception):
            pass

        with tempfile.TemporaryDirectory() as temporary:
            captured = {}
            def capture(path, values):
                captured.update(values)
                raise EnvironmentCaptured()
            with patch.object(sys, 'argv', ['fixture', '--output', temporary]), \
                 patch.object(driver, 'docker', return_value=''), \
                 patch.object(driver, 'atomic_environment', side_effect=capture):
                with self.assertRaises(EnvironmentCaptured):
                    driver.main()
            self.assertEqual(captured['CF_ENFORCEMENT_ADDRESS'], 'fixture:50051')
            self.assertEqual(captured['AUDIT_QUEUE_CAPACITY'], '256')
            self.assertFalse(any(key.startswith(('AUDIT_JOURNAL_', 'BFF_', 'DB_')) or key in ('AUDIT_PERSISTENCE_MODE', 'MEDIATION_CORE_IMAGE', 'JOURNAL_TLS_DIRECTORY') for key in captured))
