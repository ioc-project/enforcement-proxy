# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import unittest

import yaml

from ioc_scaling.resources import ASSETS


class PlatformNetworkTest(unittest.TestCase):
    def test_internal_services_have_no_published_ports(self):
        services = yaml.safe_load((ASSETS / 'platform/docker-compose.yml').read_text())['services']
        for name in ('redis', 'event-exporter'):
            with self.subTest(service=name):
                self.assertFalse(services[name].get('ports'))

    def test_every_published_port_is_loopback_only(self):
        services = yaml.safe_load((ASSETS / 'platform/docker-compose.yml').read_text())['services']
        for name, service in services.items():
            for port in service.get('ports', []):
                with self.subTest(service=name, port=port):
                    self.assertIsInstance(port, str)
                    self.assertTrue(port.startswith('127.0.0.1:'), port)
