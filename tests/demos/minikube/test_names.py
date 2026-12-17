# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Kubernetes names preserve storage identities while adopting the SCOPE API."""
import importlib.util
from pathlib import Path
import unittest
import subprocess
import yaml
import json
import tempfile
from unittest.mock import Mock

ROOT = Path(__file__).resolve().parents[3]

class NamesTest(unittest.TestCase):
    def test_compose_names_and_explicit_installation_prefix(self):
        spec = importlib.util.spec_from_file_location('native_names', ROOT/'qualification/mini-kube/noa/runtime/names.py')
        names = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(names)
        demo = ROOT / 'qualification/mini-kube/noa'
        spec = importlib.util.spec_from_file_location('noa_settings', demo / 'runtime/settings.py')
        settings = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(settings)
        sample = settings.environment(demo / 'config/.env.sample', environ={})
        self.assertEqual(names.prefix(sample), 'ioc-noa')
        for role, suffix in {'noa':'api', 'noa-moderator':'moderator', 'noa-mcp':'mcp',
                             'noa-ui':'ui',
                             'operator':'enforcement-operator',
                             'event-exporter':'event-exporter'}.items():
            self.assertEqual(names.deployment(role, {}), 'ioc-noa-'+suffix)
            self.assertEqual(names.deployment(role, {'DEMO_CONTAINER_PREFIX':'team-demo'}), 'team-demo-'+suffix)
            self.assertEqual(names.role('team-demo-'+suffix, {'DEMO_CONTAINER_PREFIX':'team-demo'}), role)
        for prefix in ('', 'UPPER', 'bad/name', 'x'*28):
            with self.assertRaises(ValueError): names.prefix({'DEMO_CONTAINER_PREFIX':prefix})
        # Invalid naming input must fail before creating CF records or a receipt.
        spec = importlib.util.spec_from_file_location('native_provision', ROOT/'qualification/mini-kube/noa/bootstrap/provision.py')
        provision = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(provision)
        config = json.loads((ROOT/'qualification/mini-kube/noa/config/bootstrap.json').read_text())
        config['deployment_prefix'] = 'bad/name'
        management = Mock(base='http://127.0.0.1:9000')
        management.call.side_effect = AssertionError('invalid prefix reached the registry')
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory)/'owner'
            with self.assertRaises(ValueError):
                provision.provision(management, config, 'ioc-noa-demo', output)
            management.call.assert_not_called()
            self.assertFalse(output.exists())

    def test_helm_physical_names_and_stable_dns_and_storage(self):
        for prefix in ('ioc-noa', 'team-demo'):
            result = subprocess.run(['helm', 'template', 'noa-demo', str(ROOT/'qualification/mini-kube/noa/helm'),
                                     '--set', 'deploymentPrefix='+prefix], text=True, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            objects = [o for o in yaml.safe_load_all(result.stdout) if o]
            deployments = {o['metadata']['name'] for o in objects if o['kind'] == 'Deployment'}
            self.assertTrue({prefix+'-'+s for s in ('api', 'moderator', 'schedule-agent', 'itinerary-agent',
                                                   'concierge-agent', 'mcp', 'ui')} <= deployments)
            services = {o['metadata']['name'] for o in objects if o['kind'] == 'Service'}
            self.assertTrue({'ioc-noa-api', 'ioc-noa-mcp'} <= services)
            self.assertTrue(all(name.startswith('ioc-') and not name.startswith('ioc-scale-')
                                and not name.endswith('-1') for name in services))
            pvc = {o['metadata']['name'] for o in objects if o['kind'] == 'PersistentVolumeClaim'}
            self.assertNotIn('postgres-data', pvc)
            self.assertTrue({'ioc-scope-api', 'ioc-rabbitmq', 'ioc-clickhouse',
                             'ioc-otel-collector', 'ioc-norm'} <= deployments)
            self.assertIn(prefix+'-event-exporter', deployments)
