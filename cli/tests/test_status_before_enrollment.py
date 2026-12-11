# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import unittest
from unittest.mock import patch
from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config


class BeforeEnrollmentStatusTest(unittest.TestCase):
    def test_platform_only_status_does_not_require_identity_source_or_binding_crd(self):
        setup = Setup(Config(Path('/tmp/setup.json'), {'schema_version': 1, 'name': 'demo',
            'adapter': 'envoy', 'infra': 'kubernetes', 'platform': {'mode': 'external'},
            'mas': {'mode': 'existing'}, 'ce': {'mode': 'none'}, 'proxy': {},
            'kubernetes': {'context': 'selected', 'namespace': 'apps'}}))
        with patch('ioc_proxy_cli.operations.execute', return_value='') as execute:
            result = setup.status()
        self.assertEqual(result, {'name': 'demo', 'phase': 'NotEnrolled', 'bindings': []})
        self.assertEqual(execute.call_count, 1)
        self.assertIn('--ignore-not-found', execute.call_args.args[0])
