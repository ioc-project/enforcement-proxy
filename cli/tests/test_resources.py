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
from ioc_proxy_cli.operations import proxy_values, prepare_ce
from ioc_proxy_cli.resources import ASSETS, CHART, materialize_platform, verify


class ResourceTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)

    def test_installed_resources_match_recorded_source_hashes(self):
        result = verify()
        self.assertEqual(set(result), {'proxy', 'platform'})

    def test_builtin_platform_contains_cf_oxp_but_not_a_sample_mas(self):
        value = yaml.safe_load((ASSETS / 'platform/docker-compose.yml').read_text())
        self.assertTrue({'ioc-scale-cfn-svc', 'ioc-scale-cf-mgmt-svc', 'ioc-analytics-api'} <= set(value['services']))
        self.assertNotIn('noa-trip-planner', value['services'])
        self.assertNotIn('ioc-scale-cf-demo-ce', value['services'])

    def test_platform_materialization_retains_data_and_copies_protected_env(self):
        source = self.root / 'platform.env'
        source.write_text('PRIVATE_TEST_VALUE=not-a-real-secret\n')
        config = Config(self.root / 'setup.yaml', {'name': 'travel', 'platform': {'env_file': 'platform.env'}})
        target = materialize_platform(config)
        self.assertEqual((target / '.env').read_text(), source.read_text())
        self.assertEqual((target / '.env').stat().st_mode & 0o777, 0o600)
        (target / '.secrets/preserved').write_text('keep')
        materialize_platform(config)
        self.assertEqual((target / '.secrets/preserved').read_text(), 'keep')

    def test_managed_ce_policy_changes_trigger_native_recreation_in_both_infrastructures(self):
        (self.root / 'policy.json').write_text('{"rules": [], "content_rules": []}')
        identity = {'mas_id': 'mas-1'}
        for infra in ('docker-compose', 'kubernetes'):
            data = {'name': 'travel', 'infra': infra, 'ce': {'mode': 'managed', 'image': 'ce:v1', 'address': 'travel-ce:18001', 'health_url': 'http://travel-ce:18000/healthz', 'policy_file': 'policy.json'},
                    'platform': {'mode': 'external', 'cfn_url': 'http://cfn:9002', 'oxp_url': 'http://oxp:8000'}, 'kubernetes': {'namespace': 'agents'}}
            config = Config(self.root / 'setup.yaml', data)
            (self.root / 'policy.json').write_text('{"rules": [], "content_rules": []}')
            prepare_ce(config, identity)
            path = config.state / ('ce-compose.yaml' if infra == 'docker-compose' else 'ce-kubernetes.yaml')
            def generation():
                values = list(yaml.safe_load_all(path.read_text()))
                if infra == 'docker-compose':
                    return values[0]['services']['travel-ce']['labels']['ioc.cisco.com/ce-input-digest']
                return next(v for v in values if v['kind'] == 'Deployment')['spec']['template']['metadata']['annotations']['checksum/config']
            before = generation()
            (self.root / 'policy.json').write_text('{"rules": [{"id":"changed"}], "content_rules": []}')
            prepare_ce(config, identity)
            self.assertNotEqual(generation(), before)

    def test_managed_ce_endpoint_for_current_and_legacy_images(self):
        (self.root / 'policy.json').write_text('{"rules": []}')
        identity = {'mas_id': 'mas-1'}
        for infra in ('docker-compose', 'kubernetes'):
            data = {'name': 'travel', 'infra': infra, 'kubernetes': {'namespace': 'agents'},
                    'ce': {'mode': 'managed', 'image': 'ce:v1', 'address': 'travel-ce:18001',
                           'health_url': 'http://travel-ce:18000/healthz', 'policy_file': 'policy.json'},
                    'platform': {'mode': 'external', 'cfn_url': 'http://cfn:9002', 'oxp_url': 'http://oxp:8000'}}
            config = Config(self.root / 'setup.yaml', data)
            path = config.state / ('ce-compose.yaml' if infra == 'docker-compose' else 'ce-kubernetes.yaml')
            for overrides, endpoint in (
                ({}, 'http://oxp:8000'),
                ({'OXP_API_URL': 'http://old'}, 'http://old'),
                ({'SCOPE_API_URL': 'http://new', 'OXP_API_URL': 'http://old'}, 'http://new'),
            ):
                with self.subTest(infra=infra, overrides=overrides):
                    data['ce']['environment'] = overrides
                    prepare_ce(config, identity)
                    resources = list(yaml.safe_load_all(path.read_text()))
                    if infra == 'docker-compose':
                        env = resources[0]['services']['travel-ce']['environment']
                    else:
                        pod = next(r for r in resources if r['kind'] == 'Deployment')['spec']['template']['spec']
                        env = {v['name']: v['value'] for v in pod['containers'][0]['env']}
                    self.assertEqual(env['SCOPE_API_URL'], endpoint)
                    self.assertEqual(env['OXP_API_URL'], endpoint)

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
