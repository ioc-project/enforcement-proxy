# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from qualification.infra.api import Setup
from qualification.infra.config import Config
from ioc_proxy_cli.errors import SetupError


class OperationTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.data = {'schema_version': 1, 'name': 'travel', 'adapter': 'envoy', 'infra': 'docker-compose',
                     'platform': {'mode': 'external', 'cf_address': 'cfn:9003'},
                     'mas': {'mode': 'existing', 'identity_file': 'identity.yaml'},
                     'ce': {'mode': 'none'},
                     'proxy': {'env_file': 'runtime.env', 'compose_files': ['app.yaml'], 'project': 'travel', 'values_file': 'values.yaml', 'images': 'local'},
                     'kubernetes': {'context': 'test-cluster', 'namespace': 'agents', 'operator_namespace': 'agents-system', 'release': 'travel-proxy'}}
        (self.root / 'app.yaml').write_text('services: {planner: {image: "planner:test"}}\n')
        (self.root / 'runtime.env').write_text('JOURNAL_TLS_DIRECTORY=/existing/trust\n')
        (self.root / 'values.yaml').write_text('runtime: {enabled: false}\n')
        self.identity = {'workspace': 'default', 'mas_id': 'mas-existing', 'workloads': [{'workload_ref': 'compose:travel/service:planner', 'kind': 'agent', 'agent_id': 'agent-existing'}]}
        (self.root / 'identity.yaml').write_text(yaml.safe_dump(self.identity))

    def setup(self, value=None):
        return Setup(Config(self.root / 'setup.yaml', value or self.data))

    def test_custom_platform_accepts_ordered_existing_environment_files(self):
        self.data['platform'].update(mode='managed', compose_files=['app.yaml'], env_files=['runtime.env'])
        plan = self.setup().plan('platform-up')
        command = next(step['argv'] for step in plan['steps'] if 'argv' in step)
        self.assertIn('--env-file', command)

    def test_failed_platform_job_identifies_stage_without_exposing_native_output(self):
        import subprocess
        from qualification.infra.operations import platform_stages
        setup = self.setup()
        setup.config.data['platform'].update(mode='managed', compose_files=['app.yaml'],
            services=['planner'], stages=[{'action': 'run', 'services': ['planner']}])
        step = platform_stages(setup.config)[0]
        result = subprocess.CompletedProcess(step['argv'], 18, '', 'bearer-super-secret')
        with patch('subprocess.run', return_value=result), self.assertRaises(SetupError) as caught:
            setup._step(step)
        self.assertIn('platform stage run [planner]', str(caught.exception))
        self.assertIn('exit 18', str(caught.exception))
        self.assertEqual(caught.exception.code, 'native_command')
        self.assertNotIn('bearer-super-secret', str(caught.exception))

    def test_builtin_kubernetes_platform_waits_through_the_selected_api_context(self):
        self.data['infra'] = 'kubernetes'
        self.data['platform'].update(mode='managed', namespace='fabric')
        calls = []
        def execute(argv, **kwargs):
            calls.append(argv)
            return '{}'
        with (patch('qualification.infra.api.Management.for_config', side_effect=AssertionError('host endpoint dependency')),
              patch('qualification.infra.operations.execute', side_effect=execute)):
            self.setup()._wait_platform()
        self.assertEqual(len(calls), 2)
        self.assertTrue(all(command[:3] == ['kubectl', '--context', 'test-cluster'] for command in calls))
        paths = [command[-1] for command in calls]
        self.assertIn('/api/v1/namespaces/fabric/services/http:ioc-scale-cf-mgmt-svc:9000/proxy/api/internal/diagnostics/health', paths)
        self.assertIn('/api/v1/namespaces/fabric/services/http:ioc-analytics-api:8000/proxy/api/v1/sessions/?limit=1', paths)


if __name__ == '__main__':
    unittest.main()
