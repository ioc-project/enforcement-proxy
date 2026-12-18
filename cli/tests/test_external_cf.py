# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import yaml

from ioc_proxy_cli.api import Setup
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.cli import parser
from ioc_proxy_cli.config import initialize
from ioc_proxy_cli.resources import ASSETS, verify


class ExternalCF(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name).resolve() / 'ioc.yaml'
        self.path.with_name('compose.yaml').write_text('services: {planner: {image: planner}}')
        self.source = dict(version=2, name='travel', runtime=dict(type='docker-compose', file='compose.yaml'),
                           fabric=dict(cfn_name='demo-cfn'), mas=dict(mode='register'),
                           agents=[dict(name='Planner', service='planner')])
        env = patch.dict(os.environ, {'IOC_CF_MANAGEMENT_URL': 'http://localhost:9000',
                                      'IOC_CF_ENFORCEMENT_ADDRESS': 'cf:9003'}, clear=True)
        env.start()
        self.addCleanup(env.stop)

    def load(self, **changes):
        self.path.write_text(yaml.safe_dump(dict(self.source, **changes)))
        return Setup(self.path)

    def test_no_bootstrap_commands_or_recipes(self):
        self.assertEqual(set(verify()), {'proxy'})
        self.assertFalse((ASSETS / 'platform').exists())
        help_text = parser().format_help()
        setup = self.load()
        for action in ('platform-up', 'platform-stop', 'platform-restart', 'ce-up', 'apply-platform', 'bind-workspace'):
            self.assertNotIn(action, help_text)
            with self.subTest(action=action), self.assertRaisesRegex(SetupError, 'unsupported'):
                setup.run(action)
        self.assertFalse(setup.config.state.exists())

    def test_reject_managed_and_private_inputs_before_mutation(self):
        with patch('subprocess.run', side_effect=AssertionError), patch('urllib.request.OpenerDirector.open', side_effect=AssertionError):
            for changes in (dict(platform={'mode':'managed'}), dict(platform={'mode':'external', 'bind_workspace':True}),
                            dict(ce={'mode':'managed'}), dict(ce={'mode':'custom'}),
                            dict(runtime={'type':'docker-compose', 'lifecycle':'staged'})):
                with self.subTest(changes=changes), self.assertRaises(SetupError):
                    self.load(**changes).up()
            for args in (dict(platform='managed'), dict(ce='managed'), dict(ce='custom')):
                self.path.unlink(missing_ok=True)
                with self.subTest(args=args), self.assertRaises(SetupError):
                    initialize(self.path, 'envoy', 'docker-compose', **args)
                self.assertFalse(self.path.exists())
            self.assertEqual(list(self.path.parent.iterdir()), [self.path.with_name('compose.yaml')])

    def test_external_is_default_and_explicit_external_is_compatible(self):
        plan = self.load().plan()
        self.assertEqual(self.load(platform={'mode':'external'}).plan(), plan)
        for ce in ({}, {'ce': {'address':'engine:50051'}}):
            setup = self.load(**ce)
            steps = setup.plan()['steps']
            self.assertEqual([s.get('operation') for s in steps if s['component']=='mas'],
                             ['register'] + (['associate-ce'] if ce else []))
            for step in steps + setup.plan('down')['steps']:
                self.assertIn(step['component'], ('proxy', 'application', 'mas'))
            self.assertFalse(setup.config.state.exists())

    def test_existing_identities_need_only_enforcement_address(self):
        del os.environ['IOC_CF_MANAGEMENT_URL']
        setup = self.load(fabric={}, mas={'mode':'existing', 'id':'mas-1'},
                          agents=[{'id':'agent-1', 'service':'planner'}])
        with patch('ioc_proxy_cli.management.Management.for_config', side_effect=AssertionError):
            self.assertTrue(all(step['component']=='proxy' for step in setup.plan()['steps']))
