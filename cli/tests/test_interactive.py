# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import unittest
from unittest.mock import patch

from ioc_scaling.interactive import wizard, use_color


class InteractiveTest(unittest.TestCase):
    def test_wizard_collects_independent_adapter_infra_and_optional_components(self):
        with patch('ioc_scaling.interactive.choose', side_effect=['shadi', 'kubernetes', 'minikube', 'managed', 'register', 'demo']), patch('ioc_scaling.interactive.ask_context', return_value='travel-local'), patch('ioc_scaling.interactive.ask_name', return_value='travel'):
            result = wizard({'profile': 'generic'})
        self.assertEqual(result, {'profile': 'generic', 'name': 'travel', 'adapter': 'shadi', 'infra': 'kubernetes', 'cluster_provider': 'minikube', 'context': 'travel-local', 'platform': 'managed', 'mas': 'register', 'ce': 'demo'})

    def test_explicit_choices_are_kept_without_asking(self):
        choices = {'profile': 'generic', 'name': 'travel', 'adapter': 'envoy', 'infra': 'docker-compose', 'platform': 'external', 'mas': 'existing', 'ce': 'none'}
        with patch('ioc_scaling.interactive.choose', side_effect=AssertionError('unexpected question')), patch('ioc_scaling.interactive.ask_name', side_effect=AssertionError('unexpected question')):
            self.assertEqual(wizard(choices), choices)

    def test_no_color_and_non_tty_disable_color(self):
        self.assertFalse(use_color(tty=True, environment={'NO_COLOR': ''}))
        self.assertFalse(use_color(tty=False, environment={}))
        self.assertTrue(use_color(tty=True, environment={}))
