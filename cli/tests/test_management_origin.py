# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import unittest

from ioc_proxy_cli.config import Config
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.management import Management, _identity


class ManagementOriginTest(unittest.TestCase):
    def config(self, origin, endpoint='http://127.0.0.1:19000'):
        return Config(Path('/tmp/setup.json'), {'infra': 'kubernetes',
            'platform': {'management_url': endpoint, 'management_origin': origin},
            'kubernetes': {'context': 'demo', 'namespace': 'agents'}})

    def test_forwarding_port_changes_keep_explicit_cluster_service_origin(self):
        origin = 'kubernetes:demo/namespace:agents/service:management:9000'
        first = Management.for_config(self.config(origin))
        second = Management.for_config(self.config(origin, 'http://127.0.0.1:19001'))
        self.assertEqual(first.origin, origin)
        self.assertEqual(second.origin, origin)
        self.assertNotEqual(first.base, second.base)

    def test_wrong_cluster_or_nonlocal_forward_origin_is_rejected(self):
        for origin, endpoint in (
            ('kubernetes:other/namespace:agents/service:management:9000', 'http://127.0.0.1:19000'),
            ('kubernetes:demo/namespace:agents/service:management:9000', 'http://remote.test:9000'),
            ('kubernetes:demo/namespace:agents/service:management:99999', 'http://127.0.0.1:19000'),
        ):
            with self.subTest(origin=origin, endpoint=endpoint), self.assertRaises(SetupError):
                Management.for_config(self.config(origin, endpoint))

    def test_absent_provider_list_does_not_add_empty_identity_fields(self):
        result = _identity({'agents': [], 'mcp_servers': []}, {}, 'mas-one')
        self.assertEqual(result, {'workspace': 'default', 'mas_id': 'mas-one', 'workloads': []})
