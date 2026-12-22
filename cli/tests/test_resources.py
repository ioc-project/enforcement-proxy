# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

import yaml

from ioc_proxy_cli.config import Config
from ioc_proxy_cli.operations import proxy_values
from ioc_proxy_cli.resources import ASSETS, CHART, verify


class ResourceTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)

    def test_installed_resources_match_recorded_source_hashes(self):
        result = verify()
        self.assertEqual(set(result), {'proxy'})

    @unittest.skipUnless(shutil.which('helm') or Path('/opt/homebrew/bin/helm').exists(), 'Helm is not installed')
    def test_kubernetes_proxy_chart_renders_envoy_with_exact_ids(self):
        helm = shutil.which('helm') or '/opt/homebrew/bin/helm'
        (self.root / 'values.yaml').write_text('''operator:
  release: {bundleConfigMap: qualified-release}
  istio: {telemetryProvider: existing-otel}
  runtime:
    CF_ENFORCEMENT_TIMEOUT: 3s
''')
        for adapter in ('envoy',):
            data = {'name': 'travel', 'infra': 'kubernetes', 'adapter': adapter,
                    'platform': {'cf_address': 'cfn:9003'}, 'proxy': {'values_file': 'values.yaml'},
                    'kubernetes': {'namespace': 'agents'}}
            config = Config(self.root / 'setup.yaml', data)
            identity = {'workspace': 'default', 'mas_id': 'mas-exact', 'workloads': [{'workload_ref': 'kubernetes:agents/Deployment:planner', 'kind': 'agent', 'agent_id': 'agent-exact'}]}
            proxy_values(config, identity)
            result = subprocess.run([helm, 'template', 'travel-proxy', str(CHART), '--namespace', 'agents-system', '-f', str(config.state / 'proxy-values.yaml')], text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            docs = list(yaml.safe_load_all(result.stdout))
            self.assertFalse(any(d and d['kind'] == 'Deployment' and
                                 d['metadata']['name'] in ('frontend', 'mediation-core', 'postgres') for d in docs))
            source = next(d for d in docs if d and d['kind'] == 'ConfigMap' and d['metadata']['name'] == 'travel-identities')
            self.assertEqual(source['data']['adapter'], adapter)
            self.assertEqual(yaml.safe_load(source['data']['identity.yaml']), identity)


if __name__ == '__main__':
    unittest.main()
