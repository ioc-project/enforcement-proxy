# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import io
import unittest
from urllib.error import HTTPError
from unittest.mock import patch

from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.management import Management


class ManagementDiagnosticsTest(unittest.TestCase):
    def test_conflict_reports_owned_resource_recovery_without_response_secrets(self):
        client = Management('http://localhost:9000')
        error = HTTPError('http://localhost:9000/api/workspaces', 409, 'Conflict', {},
                          io.BytesIO(b'{"token": "private-value"}'))
        with patch.object(client.opener, 'open', side_effect=error):
            with self.assertRaises(SetupError) as caught:
                client.call('/api/workspaces', 'POST', {'name': 'existing'})
        self.assertEqual(caught.exception.code, 'management_conflict')
        self.assertIn('409', str(caught.exception))
        self.assertIn('existing', str(caught.exception))
        self.assertNotIn('private-value', str(caught.exception))

    def test_explicitly_accepted_conflict_retains_idempotent_association(self):
        client = Management('http://localhost:9000')
        error = HTTPError('http://localhost:9000/api/cognition-engines', 409, 'Conflict', {}, None)
        with patch.object(client.opener, 'open', side_effect=error):
            self.assertIsNone(client.call('/api/cognition-engines', 'POST', {}, accept=(409,)))
