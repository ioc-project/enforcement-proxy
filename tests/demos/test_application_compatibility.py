# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""The shared checker accepts real demo inputs without claiming live qualification."""
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.config import Config
from ioc_proxy_cli.application_profile import initialize_application
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.resources import PROXY
from tests.demos import test_compose


class DemoCompatibilityTest(unittest.TestCase):
    def test_example_mas_generic_profile_to_read_only_checks(self):
        demo = test_compose.ROOT / 'qualification/docker-compose/example-mas'
        for adapter in ('envoy', 'openshell'):
            with self.subTest(adapter=adapter), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                registration = {'name': 'example-onboarding', 'agents': [
                    {'key': name, 'name': name,
                     'workload_ref': 'compose:example-onboarding/service:' + name}
                    for name in ('coordinator', 'worker')], 'mcp_servers': [
                        {'key': 'mcp', 'name': 'Text tools', 'transport': 'streamable-http',
                         'workload_ref': 'compose:example-onboarding/service:mcp',
                         'config': {'url': 'http://mcp:8000/mcp'}}]}
                (root / 'registration.yaml').write_text(yaml.safe_dump(registration))
                (root / 'runtime.env').write_text(
                    f'DEMO_ROOT={demo}\nDEMO_PLATFORM=linux/arm64\n'
                    'OTLP_HTTP_ENDPOINT=http://collector:4318\n'
                    'EXAMPLE_OPENSHELL_OTLP_HTTP_ENDPOINT=http://collector:4318\n'
                    'EXAMPLE_RUNTIME_UID=1000\nEXAMPLE_RUNTIME_GID=1000\n'
                    'CF_ENFORCEMENT_ADDRESS=cfn:9003\nCF_ENFORCEMENT_ALLOW_PLAINTEXT=true\n'
                    'MAX_MEDIATED_BODY_BYTES=65536\nAUDIT_CAPTURE_MAX_BYTES=4096\n'
                    'AUDIT_REDACT_PATTERNS=[]\n')
                profile = root / 'application.yaml'
                profile.write_text(yaml.safe_dump({'schema_version': 1, 'name': 'example-onboarding',
                    'defaults': {'platform': {'mode': 'external', 'cf_address': 'cfn:9003'},
                                 'mas': {'mode': 'register', 'registration_file': 'registration.yaml'}},
                    'deployments': {'docker-compose': {'proxy': {
                        'project': 'example-onboarding', 'env_file': 'runtime.env',
                        'compose_files': [str(demo / f'compose/compose.{adapter}.yaml'),
                            str(PROXY / 'deployments/compose/enforcement-proxy-runtime/compose.yaml')]}}}}))
                destination = root / 'installation/setup.yaml'
                # No credentials or caller Compose selections enter this offline exercise.
                environment = {key: os.environ[key] for key in ('PATH', 'HOME') if key in os.environ}
                with patch.dict(os.environ, environment, clear=True):
                    initialize_application(destination, profile=profile, adapter=adapter, infra='docker-compose')
                    config = Config.load(destination)
                    setup = Setup(config)
                    self.assertTrue(setup.doctor()['ready'])
                    report = setup.compatibility()
                    self.assertEqual(report['status'], 'needs-verification', report['checks'])
                    self.assertEqual(report['qualification'], 'not-run')
                    self.assertEqual([(c['workload_ref'].rsplit(':', 1)[-1], c['protocol'])
                                      for c in report['coverage']], [('coordinator', 'a2a'), ('worker', 'mcp')])
                    self.assertIn('register', [s.get('operation') for s in setup.plan()['steps']])
                    self.assertFalse(config.state.exists())
                    # A known unsupported transport must stop before registration/runtime mutation.
                    registration['mcp_servers'][0]['transport'] = 'stdio'
                    (root / 'registration.yaml').write_text(yaml.safe_dump(registration))
                    with (patch('ioc_proxy_cli.api.register', side_effect=AssertionError('registration')),
                          patch('ioc_proxy_cli.api.native.runtime_environment', side_effect=AssertionError('runtime'))):
                        with self.assertRaisesRegex(SetupError, 'mcp_transport'):
                            setup.run('up')
                    self.assertFalse(config.state.exists())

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
