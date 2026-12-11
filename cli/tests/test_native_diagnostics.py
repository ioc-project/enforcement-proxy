# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import sys
import unittest

from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.operations import execute


class NativeDiagnosticsTest(unittest.TestCase):
    def test_conflicts_have_actionable_diagnostics_without_native_secrets(self):
        cases = (
            ('psql: error: FATAL:  password authentication failed for user "demo"', 'database_authentication_failed', 'volume'),
            ('Pool overlaps with other one on this address space', 'network_overlap', 'subnet'),
            ('all predefined address pools have been fully subnetted', 'network_exhausted', 'address pools'),
            ('Bind for 0.0.0.0:9000 failed: port is already allocated', 'port_conflict', 'port'),
            ('network demo was found but has incorrect label com.docker.compose.network', 'resource_conflict', 'ownership'),
            ('invalid mount config for type "bind": bind source path does not exist: /host_mnt/private/ce-config.json',
             'bind_source_unavailable', 'daemon'),
        )
        for native_error, code, hint in cases:
            with self.subTest(code=code):
                script = 'import sys; sys.stderr.write(sys.argv[1]); sys.exit(1)'
                with self.assertRaises(SetupError) as caught:
                    execute([sys.executable, '-c', script, native_error + ' token=private-value'])
                self.assertEqual(caught.exception.code, code)
                self.assertIn(hint, str(caught.exception))
                self.assertNotIn('private-value', str(caught.exception))

    def test_unknown_native_errors_keep_generic_sanitized_fallback(self):
        with self.assertRaises(SetupError) as caught:
            execute([sys.executable, '-c', 'import sys; sys.stderr.write("secret-value"); sys.exit(2)'])
        self.assertEqual(caught.exception.code, 'native_command')
        self.assertNotIn('secret-value', str(caught.exception))
