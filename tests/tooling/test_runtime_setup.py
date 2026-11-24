# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Canonical runtime commands without a Docker daemon or a host controller."""
from contextlib import nullcontext
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('runtime_setup_native', ROOT / 'scripts/runtime/native_storage.py')
native = importlib.util.module_from_spec(spec)
spec.loader.exec_module(native)


class VirginNativeRecoveryTests(unittest.TestCase):
    def test_readonly_proof_requires_exact_private_marker_only(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            marker = root / 'storage-owner.json'
            owner = {'version': 1, 'scope': 'scope', 'uid': os.getuid(), 'gid': os.getgid()}
            marker.write_text(json.dumps(owner))
            marker.chmod(0o600)

            def proof():
                return subprocess.run([sys.executable, '-c', native.VERIFY_VIRGIN_VOLUME,
                    str(root), str(owner['uid']), str(owner['gid']), 'scope'], capture_output=True, text=True)

            result = proof()
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(json.loads(result.stdout), {'virgin': True})
            for name in ('deployments.json', 'supervisor', 'installations', 'signer', 'deployments.json.pending-interrupted'):
                with self.subTest(nonvirgin=name):
                    path = root / name
                    path.mkdir()
                    self.assertNotEqual(proof().returncode, 0)
                    path.rmdir()
            for raw in ('{broken', '{"version":1,"version":1}', json.dumps(owner | {'scope': 'foreign'}), json.dumps(owner | {'uid': owner['uid'] + 1})):
                with self.subTest(marker=raw):
                    marker.write_text(raw)
                    self.assertNotEqual(proof().returncode, 0)
            marker.write_text(json.dumps(owner))
            marker.chmod(0o644)
            self.assertNotEqual(proof().returncode, 0)
            marker.unlink()
            marker.symlink_to(root.parent / 'missing-marker')
            self.assertNotEqual(proof().returncode, 0)
            marker.unlink()
            self.assertNotEqual(proof().returncode, 0)

    def fixture(self, root, *, recover=True, foreign_volume=False, nonvirgin=False, foreign_controller=False):
        engine = 'engine'
        scope = native.hashlib.sha256((engine + '\0' + str(root.resolve())).encode()).hexdigest()
        volume = 'ioc-adapter-state-' + scope[:20]
        point = '/var/lib/docker/volumes/' + volume + '/_data'
        calls = []

        def docker(args, **kwargs):
            args = tuple(args)
            calls.append(args)
            if args[0] == 'info':
                return engine
            if args[:2] == ('volume', 'ls'):
                return volume
            if args[:2] == ('volume', 'inspect'):
                return json.dumps({'Driver': 'local', 'Options': None, 'Mountpoint': point,
                    'Labels': {native.LABEL: 'foreign' if foreign_volume else scope, 'ioc.cisco.com/engine': engine}})
            if args[:2] == ('image', 'inspect'):
                return json.dumps({'Id': 'sha256:image', 'Config': {'Labels': {native.PLATFORM_LABEL: 'docker'}}})
            if args[0] == 'run' and native.VERIFY_VIRGIN_VOLUME in args:
                self.assertIn('type=volume,source=' + volume + ',target=' + point + ',readonly', args)
                self.assertNotIn('/var/run/docker.sock', ' '.join(args))
                self.assertIn('--read-only', args)
                self.assertEqual(args[args.index('--network') + 1], 'none')
                if nonvirgin:
                    raise OSError('native state is not virgin')
                return '{"virgin":true}'
            if args[0] == 'run' and native.INITIALIZE_VOLUME in args:
                return '{"socket_gid":20}'
            if args[0] == 'ps':
                return 'existing-controller'
            if args[0] == 'inspect':
                return json.dumps({'Config': {'Labels': {native.LABEL: 'foreign' if foreign_controller else scope,
                    'com.docker.compose.project': 'ioc-enforcement-proxy-operator-' + scope[:20]}},
                    'Mounts': [{'Type': 'volume', 'Name': volume, 'Destination': point}]})
            if args[0] == 'compose':
                return ''
            raise AssertionError(args)

        def write(path, value):
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(json.dumps(value))

        helpers = SimpleNamespace(enrollment_lock=lambda _: nullcontext(), atomic_document=write,
            load_environment=lambda _: {}, enrollment_key=lambda entry: entry['project'],
            current_revision=lambda *a, **k: 0, enrollment_ready=lambda *a, **k: True)
        with patch.object(native, 'frozen_transport', return_value={}), patch.object(native, 'command', side_effect=docker):
            controller = native.NativeController(ROOT, root, helpers, recover_virgin=recover)
        controller._docker = lambda *args, **kwargs: docker(args, **kwargs)
        return controller, calls, point

    def test_enrollment_recovers_virgin_volume_through_normal_locator_path(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            controller, calls, point = self.fixture(root)
            entry = {'project': 'owned', 'environment_file': str(root / 'owner.env'),
                'output_directory': str(root / 'installations/context/mas')}
            published = []
            controller._base_service = lambda _: {}
            controller._service = lambda *args: {'container_name': controller.name}
            controller._manifest = lambda: {'version': 1, 'state_directory': point + '/supervisor', 'deployments': []}
            controller._publish = published.append
            with patch.object(native.StateReader, '_inspect', return_value={'State': {'Running': True}}):
                controller.enroll(entry, 1)
            proof = next(i for i, args in enumerate(calls) if native.VERIFY_VIRGIN_VOLUME in args)
            initialized = next(i for i, args in enumerate(calls) if native.INITIALIZE_VOLUME in args)
            compose = next(i for i, args in enumerate(calls) if args[0] == 'compose')
            self.assertLess(proof, initialized)
            self.assertLess(initialized, compose)
            locator = json.loads((root / native.LOCATOR).read_text())
            self.assertEqual(locator['scope'], controller.scope)
            self.assertEqual(locator['volume'], controller.volume)
            self.assertEqual(published[0]['deployments'][0]['output_directory'], point + '/installations/context/mas')

    def test_foreign_or_nonvirgin_volume_never_initializes_or_publishes(self):
        for options in ({'foreign_volume': True}, {'nonvirgin': True}):
            with self.subTest(options=options), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary).resolve()
                controller, calls, _ = self.fixture(root, **options)
                entry = {'environment_file': str(root / 'owner.env')}
                with patch.object(controller, '_ensure_container') as ensure, patch.object(controller, '_publish') as publish:
                    with self.assertRaises((ValueError, OSError)):
                        controller.enroll(entry, 1)
                    ensure.assert_not_called()
                    publish.assert_not_called()
                self.assertFalse((root / native.LOCATOR).exists())
                self.assertFalse(any(native.INITIALIZE_VOLUME in args or args[0] == 'compose' for args in calls))
                self.assertFalse(any(args[0] in ('stop', 'rm') or args[:2] == ('volume', 'rm') for args in calls))

    def test_foreign_controller_collision_cannot_create_locator(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            controller, calls, _ = self.fixture(root, foreign_controller=True)
            controller._base_service = lambda _: {}
            controller._service = lambda *args: {'container_name': controller.name}
            with patch.object(controller, '_publish') as publish:
                with self.assertRaisesRegex(ValueError, 'another owner'):
                    controller.enroll({'environment_file': str(root / 'owner.env')}, 1)
                publish.assert_not_called()
            self.assertFalse((root / native.LOCATOR).exists())
            self.assertFalse(any(args[0] == 'compose' for args in calls))

    def test_non_enrollment_keeps_missing_locator_guard(self):
        with tempfile.TemporaryDirectory() as temporary:
            with self.assertRaisesRegex(ValueError, 'locator.*recovery'):
                self.fixture(Path(temporary), recover=False)

    def test_enrollment_reads_existing_inventory_with_qualified_rebuild_image(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            controller, calls, point = self.fixture(root)
            entry = {'project': 'owned', 'environment_file': str(root / 'owner.env'),
                'output_directory': str(root / 'installations/context/mas')}
            old = {'version': 1, 'kind': 'docker-volume', 'container': controller.name,
                'project': controller.project, 'scope': controller.scope, 'engine_id': controller.engine,
                'volume': controller.volume, 'mountpoint': point, 'image_id': 'sha256:removed', 'user': '501:20'}
            (root / native.LOCATOR).write_text(json.dumps(old))
            controller.reader = native.StateReader(root)
            controller._base_service = lambda _: {}
            controller._service = lambda *args: {'container_name': controller.name}
            published = []
            controller._publish = published.append
            manifest = {'version': 1, 'state_directory': point + '/supervisor',
                'deployments': [{'project': 'unrelated', 'output_directory': point + '/installations/other'}]}
            reads = []

            def read(args, **kwargs):
                self.assertEqual(args[0], 'run')
                self.assertIn(native.READ_METADATA, args)
                self.assertIn('sha256:image', args)
                self.assertNotIn('sha256:removed', args)
                self.assertEqual(controller.reader.locator, old)
                self.assertTrue(any(native.INITIALIZE_VOLUME in call for call in calls))
                self.assertFalse(any(call[0] == 'compose' for call in calls))
                reads.append(args)
                return json.dumps({'ok': True, 'value': manifest})

            def inspect(reader, **kwargs):
                return {'State': {'Running': reader.locator['image_id'] != 'sha256:removed'}}

            with patch.object(native, 'command', side_effect=read), \
                    patch.object(native.StateReader, '_inspect', autospec=True, side_effect=inspect):
                controller.enroll(entry, 1)
            self.assertEqual(len(reads), 1)
            self.assertEqual({entry['project'] for entry in published[0]['deployments']}, {'owned', 'unrelated'})
            self.assertEqual(controller.reader.locator['image_id'], 'sha256:image')


class NativeMetadataImageTests(unittest.TestCase):
    def reader(self, root):
        locator = {'version': 1, 'kind': 'docker-volume', 'container': 'owned-controller',
            'scope': 'scope', 'engine_id': 'engine', 'volume': 'owned-volume',
            'mountpoint': '/native', 'image_id': 'sha256:removed', 'user': '501:20'}
        (root / native.LOCATOR).write_text(json.dumps(locator))
        return native.StateReader(root), locator

    def test_only_enrollment_override_changes_stopped_readonly_helper_image(self):
        with tempfile.TemporaryDirectory() as temporary:
            reader, locator = self.reader(Path(temporary))
            with patch.object(reader, '_inspect', return_value={'State': {'Running': False}}), \
                    patch.object(native, 'command', side_effect=OSError('old image missing')) as command:
                with self.assertRaises(OSError):
                    reader.manifest()
                self.assertIn('sha256:removed', command.call_args.args[0])
            reader.metadata_image = 'sha256:qualified'
            with patch.object(reader, '_inspect', return_value={'State': {'Running': False}}), \
                    patch.object(native, 'command', return_value='{"ok":true,"value":{"deployments":["retained"]}}') as command:
                self.assertEqual(reader.manifest(), {'deployments': ['retained']})
            args = command.call_args.args[0]
            self.assertIn('sha256:qualified', args)
            self.assertNotIn('sha256:removed', args)
            self.assertEqual(args[args.index('--user') + 1], locator['user'])
            self.assertIn('type=volume,source=owned-volume,target=/native,readonly', args)
            self.assertIn('--read-only', args)
            self.assertEqual(args[args.index('--network') + 1], 'none')
            self.assertEqual(reader.locator, locator)
            self.assertEqual(json.loads((Path(temporary) / native.LOCATOR).read_text()), locator)
            with patch.object(reader, '_inspect', return_value={'State': {'Running': True}}), \
                    patch.object(native, 'command', return_value='{"ok":true,"value":{}}') as command:
                reader.manifest()
                self.assertEqual(command.call_args.args[0][:2], ['exec', 'owned-controller'])

    def test_metadata_image_override_preserves_engine_and_container_ownership_checks(self):
        for mismatch in ('engine', 'scope', 'image', 'volume'):
            with self.subTest(mismatch=mismatch), tempfile.TemporaryDirectory() as temporary:
                reader, _ = self.reader(Path(temporary))
                reader.metadata_image = 'sha256:qualified'

                def docker(args, **kwargs):
                    if args[0] == 'info':
                        return 'foreign' if mismatch == 'engine' else 'engine'
                    if args[0] == 'inspect':
                        return json.dumps({'Image': 'foreign' if mismatch == 'image' else 'sha256:removed',
                            'Config': {'Labels': {native.LABEL: 'foreign' if mismatch == 'scope' else 'scope'}},
                            'Mounts': [{'Type': 'volume', 'Name': 'foreign' if mismatch == 'volume' else 'owned-volume', 'Destination': '/native'}]})
                    raise AssertionError('unverified metadata helper must not start')

                with patch.object(native, 'command', side_effect=docker), self.assertRaises(ValueError):
                    reader.manifest()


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

    def test_build_without_token_passes_a_target_only_to_the_docker_operator(self):
        result = subprocess.run(
            ['/bin/bash', str(ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh'), 'build'],
            cwd=self.root, env=self.env,
            capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        builds = [call['args'] for call in self.log()
                  if call['tool'] == 'docker' and call['args'][:1] == ['build']]
        self.assertEqual(len(builds), 3)
        self.assertEqual({Path(args[args.index('-f') + 1]).name for args in builds},
                         {'Dockerfile.ioc-operator', 'Dockerfile.enforcement-proxy-runtime-sidecar',
                          'Dockerfile.traceparent-wasm'})
        for args in builds:
            self.assertNotIn('--secret', args)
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


class RuntimeOpenShellImagePreparationTest(unittest.TestCase):
    def test_empty_vendor_images_work_with_nounset(self):
        source = (ROOT / 'scripts/runtime/run-enforcement-proxy-runtime.sh').read_text()
        function = source.split('prepare_images() {', 1)[1].split('\ncase "$action" in', 1)[0]
        script = """set -eu
adapters=openshell
runtime_env=unused
action=up
DEV_BUILD=false
enforcement_dotenv() { printf 'local'; }
enforcement_image() { printf 'operator:test'; }
enforcement_resolve_images() { ENFORCEMENT_IMAGE_MODE=local; OPENSHELL_MIDDLEWARE_IMAGE=middleware:test; }
docker() { printf '%s\\n' "$*" >&2; }
prepare_images() {""" + function + '\nprepare_images\n'
        result = subprocess.run(['/bin/bash', '-c', script], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stderr.splitlines(), ['image inspect operator:test', 'image inspect middleware:test'])
