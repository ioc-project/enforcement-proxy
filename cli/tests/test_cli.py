# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class CLITest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)

    def cli(self, *args):
        return subprocess.run([sys.executable, '-m', 'ioc_scaling', *args],
                              cwd=self.root, env=os.environ | {'PYTHONPATH': str(ROOT / 'src')},
                              text=True, capture_output=True)

    def test_init_requires_adapter_and_infrastructure(self):
        result = self.cli('--json', 'init')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(json.loads(result.stdout)['ok'])
        self.assertEqual(list(self.root.iterdir()), [])

    def test_init_persists_each_adapter_infrastructure_combination(self):
        for adapter in ('envoy', 'shadi'):
            for infra in ('docker-compose', 'kubernetes'):
                target = self.root / f'{adapter}-{infra}.yaml'
                result = self.cli('--json', 'init', '--adapter', adapter, '--infra', infra,
                                  '--config', str(target), '--name', 'travel')
                self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
                import yaml
                value = yaml.safe_load(target.read_text())
                self.assertEqual((value['adapter'], value['infra']), (adapter, infra))
                self.assertEqual(value['platform']['mode'], 'external')
                self.assertEqual(value['ce']['mode'], 'none')
                self.assertEqual(target.stat().st_mode & 0o777, 0o600)
                self.assertTrue((self.root / (target.stem + '.inputs') / 'runtime.env').is_file())
                self.assertTrue((self.root / (target.stem + '.inputs') / 'registration.yaml').is_file())
                before = target.read_bytes()
                result = self.cli('--json', 'init', '--adapter', adapter, '--infra', infra,
                                  '--config', str(target))
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(target.read_bytes(), before)

    def test_invalid_config_is_a_json_error_without_traceback(self):
        target = self.root / 'setup.yaml'
        target.write_text('schema_version: 1\nadapter: shell\ninfra: kubernetes\n')
        result = self.cli('--json', '--config', str(target), 'plan')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(json.loads(result.stdout)['error']['code'], 'invalid_config')
        self.assertNotIn('Traceback', result.stderr)

    def test_plan_cli_returns_the_requested_lifecycle_as_one_json_object(self):
        target = self.root / 'setup.yaml'
        result = self.cli('--json', 'init', '--adapter', 'envoy', '--infra', 'docker-compose', '--config', str(target))
        self.assertEqual(result.returncode, 0, result.stdout)
        result = self.cli('--json', '--config', str(target), 'plan', '--action', 'down')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(json.loads(result.stdout)['data']['action'], 'down')


if __name__ == '__main__':
    unittest.main()
