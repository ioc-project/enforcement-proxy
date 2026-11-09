# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Integration-only writers exercise the real mandatory admission contract."""
import hashlib
import json
from pathlib import Path
import tempfile
import unittest

from scripts.integration.activation import ActivationLease


class ActivationLeaseTests(unittest.TestCase):
    def test_reference_binds_actual_spec_and_context_exit_revokes(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            spec = root / 'spec.json'
            spec.write_bytes(b'{"mediation":{}}')
            with ActivationLease(root, 'test-epoch', 'test-generation') as lease:
                state = json.loads(lease.path.read_text())
                self.assertFalse(state['revoked'])
                self.assertEqual(state['revision'], 1)
                reference = lease.reference('/config/spec.json')
                self.assertEqual(reference, {
                    'spec_path': '/config/spec.json',
                    'spec_sha256': hashlib.sha256(spec.read_bytes()).hexdigest(),
                    'activation_file': '/config/control.json',
                    'activation_epoch': 'test-epoch',
                    'activation_generation': 'test-generation',
                })
            retired = json.loads(lease.path.read_text())
            self.assertTrue(retired['revoked'])
            self.assertGreater(retired['revision'], state['revision'])

    def test_revoke_is_authoritative_and_missing_spec_cannot_be_signed(self):
        with tempfile.TemporaryDirectory() as directory:
            with ActivationLease(Path(directory)) as lease:
                with self.assertRaises(FileNotFoundError):
                    lease.reference('/config/missing.json')
                lease.revoke()
                self.assertTrue(json.loads(lease.path.read_text())['revoked'])


if __name__ == '__main__':
    unittest.main()
