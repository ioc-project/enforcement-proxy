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
        return subprocess.run([sys.executable, '-m', 'ioc_proxy_cli', *args],
                              cwd=self.root, env=os.environ | {'PYTHONPATH': str(ROOT / 'src')},
                              text=True, capture_output=True)

    def test_init_requires_adapter_and_infrastructure(self):
        result = self.cli('--json', 'init')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(json.loads(result.stdout)['ok'])
        self.assertEqual(list(self.root.iterdir()), [])

    def test_removed_shadi_adapter_cannot_initialize_or_load_configuration(self):
        result = self.cli('--json', 'init', '--adapter', 'shadi', '--infra', 'docker-compose')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(json.loads(result.stdout)['error']['code'], 'arguments')
        self.assertEqual(list(self.root.iterdir()), [])
        target = self.root / 'removed.yaml'
        target.write_text('schema_version: 1\nadapter: shadi\ninfra: docker-compose\n')
        result = self.cli('--json', '--config', str(target), 'plan')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(json.loads(result.stdout)['error']['code'], 'invalid_config')
        self.assertIn('envoy|openshell', json.loads(result.stdout)['error']['message'])

    def test_init_persists_each_adapter_infrastructure_combination(self):
        for adapter in ('envoy', 'openshell'):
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

    def test_init_accepts_native_mas_inputs_without_an_application_repository(self):
        import yaml
        runtime = self.root / 'owner.env'
        runtime.write_text('CF_ENFORCEMENT_ALLOW_PLAINTEXT=true\n')
        identity = self.root / 'canonical.yaml'
        identity.write_text('workspace: default\nmas_id: registered\nworkloads: []\n')
        compose = self.root / 'application.yaml'
        compose.write_text('services: {planner: {image: example/planner:v1}}\n')
        original = {p: p.read_bytes() for p in (runtime, identity, compose)}
        target = self.root / 'installation/setup.yaml'
        result = self.cli('--json', 'init', '--name', 'travel', '--adapter', 'openshell',
                          '--infra', 'docker-compose', '--env-file', str(runtime),
                          '--identity-file', str(identity), '--compose-file', str(compose),
                          '--project', 'existing-mas', '--images', 'local', '--config', str(target))
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        config = yaml.safe_load(target.read_text())
        self.assertNotIn('application', config)
        self.assertEqual(config['mas']['identity_file'], str(identity.resolve()))
        self.assertEqual(config['proxy']['env_file'], str(runtime.resolve()))
        self.assertEqual(config['proxy']['compose_files'], [str(compose.resolve())])
        self.assertEqual(config['proxy']['project'], 'existing-mas')
        self.assertEqual(config['proxy']['images'], 'local')
        self.assertEqual({p: p.read_bytes() for p in original}, original)

    def test_help_exposes_generic_setup_without_demo_or_source_build_commands(self):
        result = self.cli('--help')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('platform-up', result.stdout)
        for command in ('mcp-verify', 'verify', 'build'):
            with self.subTest(command=command):
                result = self.cli('--json', command)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(json.loads(result.stdout)['error']['code'], 'arguments')

    def test_inspection_help_and_parser_reject_dry_run(self):
        for command in ('config', 'doctor', 'status', 'images', 'logs', 'request', 'port-forward'):
            with self.subTest(command=command):
                help_result = self.cli(command, '--help')
                self.assertEqual(help_result.returncode, 0)
                self.assertNotIn('--dry-run', help_result.stdout)
                args = [command, '/api/example'] if command == 'request' else [command]
                result = self.cli('--json', *args, '--dry-run')
                self.assertEqual(result.returncode, 2)
                self.assertEqual(json.loads(result.stdout)['error']['code'], 'arguments')
                self.assertIn('unrecognized arguments', json.loads(result.stdout)['error']['message'])
                self.assertEqual(result.stderr, '')
                self.assertEqual(list(self.root.iterdir()), [])

    def test_lifecycle_and_plan_help_expose_dry_run(self):
        for command in ('up', 'down', 'register', 'bind-workspace', 'associate-ce', 'ce-up', 'platform-up', 'platform-stop', 'plan'):
            with self.subTest(command=command):
                result = self.cli(command, '--help')
                self.assertEqual(result.returncode, 0)
                self.assertIn('--dry-run', result.stdout)

    def test_plan_dry_run_preserves_selected_action(self):
        target = self.root / 'setup.yaml'
        result = self.cli('--json', 'init', '--adapter', 'envoy', '--infra', 'docker-compose', '--config', str(target))
        self.assertEqual(result.returncode, 0, result.stdout)
        normal = self.cli('--json', '--config', str(target), 'plan', '--action', 'down')
        preview = self.cli('--json', '--config', str(target), 'plan', '--action', 'down', '--dry-run')
        self.assertEqual(preview.returncode, 0, preview.stdout)
        self.assertEqual(json.loads(preview.stdout), json.loads(normal.stdout))


if __name__ == '__main__':
    unittest.main()
