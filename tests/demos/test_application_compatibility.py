# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""The shared checker accepts real demo inputs without claiming live qualification."""
import json
from pathlib import Path
import tempfile
import unittest

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config
from tests.demos import test_compose


class DemoCompatibilityTest(unittest.TestCase):
    def test_both_noa_adapters_have_declared_network_coverage(self):
        for adapter in ('envoy', 'openshell'):
            with self.subTest(adapter=adapter), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                model = test_compose.DemoComposeTest().render_noa(adapter)
                roles = ['noa-moderator', 'noa-schedule-agent', 'noa-itinerary-agent', 'noa-concierge-agent']
                if adapter == 'envoy':
                    roles.append('noa')
                else:
                    roles[0] = 'noa'
                ids = {'mas_id': 'registered', 'workloads': [
                    {'workload_ref': 'compose:noa-test/service:' + name, 'kind': 'agent', 'agent_id': name}
                    for name in roles] + [{'workload_ref': 'compose:noa-test/service:noa-mcp',
                        'kind': 'mcp_server', 'mcp_server_id': 'mcp-canonical'}],
                    'external_destinations': [{'setting': 'AI_GATEWAY_BASE_URL', 'agent_id': 'model-canonical'}]}
                (root / 'identities.json').write_text(json.dumps(ids))
                (root / 'application.json').write_text(json.dumps(model))
                config = Config(root / 'setup.json', {'schema_version': 1, 'name': 'noa',
                    'adapter': adapter, 'infra': 'docker-compose', 'platform': {'mode': 'external'},
                    'mas': {'mode': 'existing', 'identity_file': 'identities.json'}, 'ce': {'mode': 'none'},
                    'proxy': {'project': 'noa-test', 'application_files': ['application.json']}})
                report = Setup(config).compatibility()
                self.assertEqual(report['status'], 'needs-verification', report['checks'])
                self.assertTrue({'a2a', 'mcp', 'llm'} <= {c['protocol'] for c in report['coverage']})
                self.assertFalse(config.state.exists())


if __name__ == '__main__':
    unittest.main()
