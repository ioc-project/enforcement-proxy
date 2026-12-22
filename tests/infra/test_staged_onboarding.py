# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import subprocess
import sys
import json
import tempfile
import unittest
from pathlib import Path

import yaml

from qualification.infra.api import Setup
from qualification.infra.config import Config
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.management import registration_manifest
from qualification.infra.staged import select


class StagedOnboardingTest(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.path = Path(root.name).resolve() / 'ioc.yaml'
        self.source = dict(version=2, name='owner',
            runtime=dict(type='docker-compose', lifecycle='staged', project='example', files=['app.yaml']),
            fabric=dict(management_url='http://localhost:9000'),
            mas=dict(mode='register', identity_file='canonical.json', name='Example'),
            agents=[dict(name='worker', service='one')],
            proxy=dict(adapter='envoy', native_environment_file='.env', native_state_directory='native'))

    def load(self):
        self.path.write_text(yaml.safe_dump(self.source))
        return Config.load(self.path)

    def test_only_private_runner_can_preview_fixture_stages(self):
        self.load()
        runner = Path(__file__).resolve().parents[2] / 'qualification/runner.py'
        args = ['--config', str(self.path), 'register', '--dry-run']
        private = subprocess.run([sys.executable, '-I', str(runner), *args], text=True, capture_output=True)
        self.assertEqual(private.returncode, 0, private.stderr)
        self.assertEqual(json.loads(private.stdout)['data']['action'], 'register')
        public = subprocess.run([sys.executable, '-I', '-m', 'ioc_proxy_cli', '--json', *args],
                                text=True, capture_output=True)
        self.assertNotEqual(public.returncode, 0)
        self.assertFalse(json.loads(public.stdout)['ok'])
        self.assertEqual(list(self.path.parent.iterdir()), [self.path])

    def test_same_document_selects_registration_then_native_identity(self):
        config = self.load()
        registration = select(config, 'register')
        proxy = select(config, 'proxy-up')
        self.assertEqual(registration.state, config.root / 'management')
        self.assertEqual(proxy.state, config.root / 'state')
        self.assertEqual(registration.identity_path, proxy.identity_path)
        self.assertEqual(registration_manifest(registration)['agents'][0]['workload_ref'],
                         'compose:example/service:one')
        self.assertEqual(proxy.data['mas']['mode'], 'existing')
        self.assertEqual(Setup(config).plan('register')['action'], 'register')
        with self.assertRaisesRegex(SetupError, 'staged activation'):
            Setup(config).run('up')
        for action in ('ce-up', 'platform-up'):
            with self.assertRaisesRegex(SetupError, 'missing staged'):
                Setup(config).run(action)
        self.assertFalse(registration.state.exists())
        self.assertFalse(proxy.state.exists())

    def test_existing_identity_does_not_permit_another_registration(self):
        self.source['mas']['mode'] = 'existing'
        with self.assertRaisesRegex(SetupError, 'members'):
            self.load()
        self.source.pop('agents')
        with self.assertRaisesRegex(SetupError, 'missing staged'):
            Setup(self.load()).run('register')

    def test_invalid_native_inputs_fail_before_actions(self):
        for changes in [dict(unexpected=True), dict(proxy={'values_file': 'kube.yaml'}),
                        dict(proxy=dict(adapter='openshell'), agents=[dict(name=k, service='one') for k in 'ab']),
                        dict(runtime=dict(type='kubernetes', lifecycle='staged', context='dev', namespace='app',
                             operator_namespace='operator', release='demo', identity_source='source'),
                             ce=dict(patches=[{}]), proxy={})]:
            with self.subTest(changes=changes), self.assertRaises(SetupError):
                self.path.write_text(yaml.safe_dump(dict(self.source, **changes)))
                Config.load(self.path)
