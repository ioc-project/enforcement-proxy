# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml

from qualification.infra.resources import ASSETS


class PlatformNetworkTest(unittest.TestCase):
    def test_internal_services_have_no_published_ports(self):
        services = yaml.safe_load((ASSETS / 'platform/docker-compose.yml').read_text())['services']
        self.assertFalse(services['event-exporter'].get('ports'))

    def render_services(self, env_text):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            compose = root / 'docker-compose.yml'
            compose.write_bytes((ASSETS / 'platform/docker-compose.yml').read_bytes())
            env_file = root / '.env'
            env_file.write_text(env_text)
            rendered = subprocess.check_output(
                ['docker', 'compose', '--env-file', str(env_file), '-f', str(compose),
                 'config', '--format', 'json'], env={'PATH': os.environ['PATH']})
        return json.loads(rendered)['services']

    def test_ce_monitor_defaults_allow_three_probe_intervals(self):
        for source, env_text in [('minimal', 'IOC_SCALE_DB_USER=test\nIOC_SCALE_DB_PASSWORD=test\n'),
                                 ('bundled', (ASSETS / 'platform/.env.example').read_text())]:
            with self.subTest(source=source):
                env = self.render_services(env_text)['ioc-scale-cf-mgmt-svc']['environment']
                self.assertEqual(env['CE_PROBE_INTERVAL_SECONDS'], '2')
                self.assertEqual(env['CE_PROBE_TIMEOUT_SECONDS'], '1')
                self.assertEqual(env['CE_OFFLINE_THRESHOLD_SECONDS'], '6')

    def test_minimal_compose_environment_matches_scope_bootstrap(self):
        services = self.render_services('IOC_SCALE_DB_USER=test\nIOC_SCALE_DB_PASSWORD=test\n')
        self.assertNotIn('redis', services)
        api = services['ioc-analytics-api']
        self.assertEqual(api['environment']['CLICKHOUSE_DATABASE'], 'default')
        self.assertEqual(api['environment']['CACHE_ENABLED'], 'false')
        self.assertEqual(api['depends_on']['ioc-scale-db-init']['condition'], 'service_completed_successfully')

    def test_every_published_port_is_loopback_only(self):
        services = yaml.safe_load((ASSETS / 'platform/docker-compose.yml').read_text())['services']
        for name, service in services.items():
            for port in service.get('ports', []):
                with self.subTest(service=name, port=port):
                    self.assertIsInstance(port, str)
                    self.assertTrue(port.startswith('127.0.0.1:'), port)
