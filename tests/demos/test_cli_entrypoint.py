# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch

import yaml
from ioc_proxy_cli import Setup
from ioc_proxy_cli.errors import SetupError

from tests.demos import test_demo_launcher


ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('ioc_demo_launcher', ROOT / 'demos/ioc_demo_launcher.py')
ioc_demo_launcher = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ioc_demo_launcher)


class ApplicationEntryTest(unittest.TestCase):
    def setUp(self):
        lookup = patch('ioc_proxy_cli.application.metadata.entry_points')
        self.addCleanup(lookup.stop)
        entries = lookup.start()
        entry = Mock()
        entry.load.return_value = ioc_demo_launcher.launch
        entries.return_value = [entry]

    def test_public_configs_route_both_adapters_without_mutating_on_preview(self):
        for directory, target in [('docker-compose', 'docker'), ('mini-kube', 'mini-kube')]:
            for name in ('noa', 'example-mas'):
                path = ROOT / 'demos' / directory / name / 'ioc.yaml'
                source = yaml.safe_load(path.read_text())
                self.assertEqual(source['runtime']['launcher'], 'ioc-demos')
                for adapter in ('envoy', 'openshell'):
                    with self.subTest(name=name, target=target, adapter=adapter), \
                            patch.object(ioc_demo_launcher.subprocess, 'run') as run:
                        run.return_value.returncode = 0
                        setup = Setup(path)
                        setup.config.data['adapter'] = adapter
                        self.assertEqual(setup.plan(), setup.up(dry_run=True))
                        self.assertTrue(setup.down(dry_run=True)['dry_run'])
                        run.assert_not_called()
                        for action in ('doctor', 'up', 'status', 'down'):
                            self.assertTrue(getattr(setup, action)()['completed'])
                            if name == 'example-mas':
                                expected = [sys.executable, str(path.parent / 'scripts/run.py'), action,
                                            '--adapter', adapter]
                            elif target == 'mini-kube':
                                expected = [sys.executable, str(path.parent / 'runtime/run.py'), action]
                            else:
                                expected = ['bash', str(ROOT / 'scripts/demos/run-noa-docker.sh'), action, adapter]
                            self.assertEqual(run.call_args.args[0], expected)
                            self.assertEqual(run.call_args.kwargs['env']['DEMO_ADAPTER'], adapter)
                            self.assertEqual(run.call_args.kwargs['env']['DEMO_BOOTSTRAP'], 'yes')
                            self.assertEqual(run.call_args.kwargs['env']['PYTHON'], sys.executable)
                            self.assertEqual(run.call_args.kwargs['cwd'], ROOT)

    def test_advanced_actions_are_scoped_and_preserve_explicit_owner_inputs(self):
        setup = Setup(ROOT / 'demos/mini-kube/noa/ioc.yaml')
        setup.config.data['mas']['mode'] = 'existing'
        with patch.dict('os.environ', DEMO_IDENTITY_FILE='/owner/existing.json', DEMO_BUILD='false'), \
                patch.object(ioc_demo_launcher.subprocess, 'run') as run:
            run.return_value.returncode = 0
            for invalid in ('--help', '../script', 'up', 'reset', 'verify; echo bad'):
                with self.assertRaises(SetupError):
                    setup.run('app', operation=invalid)
            run.assert_not_called()
            for action in ('attach', 'verify', 'mcp-verify', 'template', 'build'):
                self.assertTrue(setup.run('app', operation=action)['completed'])
                self.assertEqual(run.call_args.args[0][-1], action)
                env = run.call_args.kwargs['env']
                self.assertEqual(env['DEMO_BOOTSTRAP'], 'no')
                self.assertEqual(env['DEMO_BUILD'], 'false')
                self.assertEqual(env['DEMO_IDENTITY_FILE'], '/owner/existing.json')

    def test_foreign_checkout_and_failed_activation(self):
        path = ROOT / 'demos/docker-compose/noa/ioc.yaml'
        with tempfile.TemporaryDirectory() as directory, patch.object(ioc_demo_launcher.subprocess, 'run') as run:
            with self.assertRaisesRegex(SetupError, 'matching demo directory'):
                Setup(shutil.copy(path, directory)).up()
            run.assert_not_called()
            run.return_value.returncode = 7
            with self.assertRaisesRegex(SetupError, 'exit 7'):
                Setup(path).up()

    def test_noa_from_fresh_checkout_to_native_runtime_and_back(self):
        demo = test_demo_launcher.DemoLauncherTest()
        self.addCleanup(demo.doCleanups)
        demo.setUp()
        _, url = demo.management()
        config = demo.demo / 'ioc.yaml'
        shutil.copy(ROOT / 'demos/docker-compose/noa/ioc.yaml', config)
        original = config.read_bytes()
        shutil.copy(ROOT / 'demos/ioc_demo_launcher.py', demo.repo / 'demos')
        # Supply editable package metadata for this temporary checkout only.
        dist = demo.repo / 'demos/ioc_enforcement_proxy_demos-0.1.0.dist-info'
        dist.mkdir()
        (dist / 'METADATA').write_text('Name: ioc-enforcement-proxy-demos\nVersion: 0.1.0\n')
        (dist / 'entry_points.txt').write_text('[ioc_proxy_cli.launchers]\nioc-demos = ioc_demo_launcher:launch\n')
        env = dict(demo.env, PYTHONPATH=str(demo.repo / 'demos'), DEMO_MGMT_URL=url)
        for action in ('plan', 'doctor', 'app config', 'up', 'status', 'down'):
            result = subprocess.run([sys.executable, '-m', 'ioc_proxy_cli', *action.split(), '-f', str(config), '--json'],
                                    env=env, cwd=demo.fixture, capture_output=True, text=True, timeout=45)
            self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
            self.assertTrue(json.loads(result.stdout)['ok'])
            self.assertNotIn('secret-fixture', result.stdout + result.stderr)
            self.assertEqual(config.read_bytes(), original)
            if action == 'plan':
                self.assertFalse(demo.calls())
                self.assertFalse((demo.demo / '.local').exists())
        self.assertEqual([r['action'] for r in demo.runtime_calls()], ['up', 'status', 'down'])
