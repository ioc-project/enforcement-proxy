"""Canonical runtime commands without a Docker daemon or a host controller."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]


class RuntimeSetupCommandsTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name).resolve()
        self.calls = self.root / "calls.jsonl"
        self.environment = self.root / "runtime.env"
        self.inputs = self.root / "application.compose.yaml"
        self.identity = self.root / "identity.yaml"
        self.inputs.write_text("services: {}")
        self.identity.write_text("workspace: default\nmas_id: supplied\nworkloads: []")
        self.environment.write_text(f"RUNTIME_IDENTITY_FILE='{self.identity}'\nRUNTIME_ADAPTER=envoy\nRUNTIME_IMAGES=local\n")
        tools = self.root / "bin"
        tools.mkdir()
        for name, body in {
            "docker": "if 'pull' in sys.argv: sys.exit(int(os.environ.get('PULL_EXIT','0')))\nif 'config' in sys.argv: print(json.dumps({'name':'selected','services':{}}))\n",
            "python3": "if len(sys.argv)>2 and sys.argv[1].endswith('/adapter_controller.py') and sys.argv[2] in ('enroll','unenroll'):\n if sys.argv[2]=='enroll':\n  from pathlib import Path\n  Path(os.environ['CAPTURED']).write_text(Path(sys.argv[sys.argv.index('--context')+1]).read_text())\n sys.exit(0)\nos.execv(" + repr(sys.executable) + ", [" + repr(sys.executable) + ", *sys.argv[1:]])\n",

        }.items():
            path = tools / name
            path.write_text(f"#!{sys.executable}\nimport json,os,sys\nwith open(os.environ['CALLS'],'a') as f:f.write(json.dumps({{'tool':{name!r},'args':sys.argv[1:]}})+'\\n')\n" + body)
            path.chmod(0o755)
        self.env = os.environ | {"PATH": str(tools) + os.pathsep + os.environ['PATH'],
            "RUNTIME_ENV": str(self.environment), "COMPOSE_FILE": str(self.inputs), "CAPTURED": str(self.root / "captured.json"),
            "CALLS": str(self.calls), "DEV_BUILD": "false", "DEV_INFRA": "docker"}
        for name in ("RUNTIME_SETUP", "RUNTIME_ADAPTER", "RUNTIME_STATE_DIRECTORY", "COMPOSE_PROJECT_NAME", "COMPOSE_ENV_FILES", "DEV_IMAGES", "GITHUB_TOKEN"):
            self.env.pop(name, None)

    def run_command(self, action, *extra, **env):
        return subprocess.run(['bash', str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'), action, *extra],
            cwd=self.root, env=self.env | env, capture_output=True, text=True)

    def log(self):
        return [json.loads(line) for line in self.calls.read_text().splitlines()] if self.calls.exists() else []

    def test_missing_identity_and_implicit_adapter_cannot_launch(self):
        self.environment.write_text('RUNTIME_IMAGES=local\n')
        result = self.run_command('up')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(c['tool'] == 'docker' for c in self.log()))
        self.environment.write_text('RUNTIME_ADAPTER=envoy\nRUNTIME_IDENTITY_FILE=missing.yaml\n')
        self.assertNotEqual(self.run_command('up').returncode, 0)
        self.assertFalse(any(c['args'][1:2] == ['enroll'] for c in self.log()))

    def test_doctor_is_offline_and_does_not_evaluate_environment(self):
        self.environment.write_text(self.environment.read_text() + 'UNUSED=$(touch evaluated)\n')
        result = self.run_command('doctor')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((self.root / 'evaluated').exists())
        self.assertTrue(all(c['tool'] != 'docker' or 'config' in c['args'] for c in self.log()))

    def test_up_uses_only_canonical_setup_and_explicit_image_preparation(self):
        result = self.run_command('up')
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.log()
        self.assertTrue(any(c['tool'] == 'docker' and c['args'][:2] == ['image','inspect'] for c in calls))
        launches = [c for c in calls if c['args'][1:2] == ['enroll']]
        self.assertEqual(len(launches), 1)
        self.assertEqual(launches[0]['args'][0], str(ROOT / 'scripts/runtime/adapter_controller.py'))
        captured = json.loads((self.root / 'captured.json').read_text())
        entry = captured['deployment']
        self.assertEqual(entry['identity_file'], str(self.identity))
        self.assertEqual(entry['project'], 'selected')
        self.assertEqual(entry['project_directory'], str(self.root))
        self.assertEqual(entry['files'][0], str(self.inputs))
        self.assertNotIn('adapter', entry)
        self.assertFalse(any('--setup' in a for c in calls for a in c['args']))

    def test_failed_pull_never_launches_controller(self):
        self.environment.write_text(self.environment.read_text().replace('RUNTIME_IMAGES=local', 'RUNTIME_IMAGES=pull'))
        result = self.run_command('up', PULL_EXIT='19')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(c['args'][1:2] == ['enroll'] for c in self.log()))

    def test_a2a_only_shadi_does_not_require_unused_native_mcp_image(self):
        self.environment.write_text(self.environment.read_text().replace('RUNTIME_ADAPTER=envoy', 'RUNTIME_ADAPTER=shadi'))
        result = self.run_command('up')
        self.assertEqual(result.returncode, 0, result.stderr)
        images = [call['args'][-1] for call in self.log() if call['tool'] == 'docker' and call['args'][:2] == ['image', 'inspect']]
        self.assertIn('ioc-enforcement-shadi-host:dev', images)
        self.assertIn('ioc-enforcement-shadi-verifier:dev', images)
        self.assertNotIn('ioc-enforcement-slim-mcp-host:dev', images)

    def test_build_passes_a_target_only_to_the_docker_operator(self):
        result = subprocess.run(
            ['/bin/bash', str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'), 'build'],
            cwd=self.root, env=self.env | {'GITHUB_TOKEN': 'unit-build-secret'},
            capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        builds = [call['args'] for call in self.log()
                  if call['tool'] == 'docker' and call['args'][:1] == ['build']]
        self.assertEqual(len(builds), 4)
        for args in builds:
            self.assertNotIn('', args)
            dockerfile = Path(args[args.index('-f') + 1]).name
            if dockerfile == 'Dockerfile.ioc-operator':
                self.assertEqual(args[args.index('--target') + 1], 'docker-runtime')
            else:
                self.assertNotIn('--target', args)
        self.assertFalse(any(call['args'][1:2] == ['enroll'] for call in self.log()))

    def test_inspection_and_retirement_need_no_source_env_or_adapter(self):
        self.environment.unlink()
        for action in ('status', 'down', 'logs'):
            with self.subTest(action=action):
                result = self.run_command(action, RUNTIME_STATE_DIRECTORY=str(self.root / 'private-state'))
                self.assertEqual(result.returncode, 0, result.stderr)
        # Inspect the engine/volume scope to detect a lost native locator even
        # when source inputs are gone; these recovery checks never mutate it.
        docker = [call['args'] for call in self.log() if call['tool'] == 'docker']
        self.assertTrue(all(args[:1] in (['info'], ['context']) or args[:2] == ['volume', 'ls'] for args in docker))

    def test_image_policy_uses_owner_file_instead_of_inherited_refs_and_aliases(self):
        self.environment.write_text(self.environment.read_text() + 'SIDECAR_IMAGE=registry.example/qualified:owner\nDEMO_SIDECAR_IMAGE=registry.example/legacy:ignored\n')
        result = self.run_command('up', SIDECAR_IMAGE='registry.example/stale:ignored')
        self.assertEqual(result.returncode, 0, result.stderr)
        images = [call['args'][-1] for call in self.log() if call['tool'] == 'docker' and call['args'][:2] == ['image', 'inspect']]
        self.assertIn('registry.example/qualified:owner', images)
        self.assertNotIn('registry.example/stale:ignored', images)
        self.assertNotIn('registry.example/legacy:ignored', images)

    def test_extra_arguments_cannot_delete_data_or_select_another_service(self):
        for action, extra in [('down','--volumes'),('up','another-service')]:
            self.assertNotEqual(self.run_command(action,extra).returncode, 0)
        self.assertEqual(self.log(), [])

    def test_help_needs_no_environment_or_setup(self):
        self.environment.unlink()
        result = self.run_command('--help')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('RUNTIME_IDENTITY_FILE', result.stdout)
        self.assertNotIn('RUNTIME_SETUP', result.stdout)
