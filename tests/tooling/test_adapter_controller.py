# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import importlib.util
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch, Mock
from types import SimpleNamespace
from datetime import datetime, timedelta, timezone

spec = importlib.util.spec_from_file_location("envoy_controller", Path(__file__).resolve().parents[2] / "scripts/runtime/adapter_controller.py")
controller = importlib.util.module_from_spec(spec)
spec.loader.exec_module(controller)


class ControllerProcessTests(unittest.TestCase):
    def test_envoy_ingress_capability_requires_exact_explicit_peers(self):
        self.assertEqual(controller.envoy_ingress_peers({'RUNTIME_ADAPTER': 'envoy', 'RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS': '{"noa":["demo-noa-ui"]}'}), {'noa':['demo-noa-ui']})
        self.assertEqual(controller.envoy_ingress_peers({'RUNTIME_ADAPTER': 'envoy'}), {})
        for value in ('[]', 'null', '{"noa":"ui"}', '{"noa":[]}', '{"noa":["*"]}', '{"noa":["ui","ui"]}'):
            with self.subTest(value=value), self.assertRaises(ValueError):
                controller.envoy_ingress_peers({'RUNTIME_ADAPTER': 'envoy', 'RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS': value})
        with self.assertRaises(ValueError):
            controller.envoy_ingress_peers({'RUNTIME_ADAPTER':'shadi','RUNTIME_ENVOY_TRUSTED_INGRESS_PEERS':'{"noa":["ui"]}'})

    def test_enrollment_rejects_filesystem_root_before_changing_permissions(self):
        with patch.object(controller.Path, 'mkdir', side_effect=AssertionError('must not mutate')):
            with self.assertRaisesRegex(ValueError, 'private absolute'):
                with controller.enrollment_lock(Path('/')):
                    self.fail('root accepted')
    def capture_fixture(self, root):
        application = root / 'application'
        application.mkdir()
        (application / 'compose.yaml').write_text('services: {}\n')
        environment = root / 'integration.env'
        environment.write_text('RUNTIME_ADAPTER=envoy\nRUNTIME_IDENTITY_FILE=identities.yaml\n')
        (root / 'identities.yaml').write_text('workspace: default\nmas_id: owner-value\nworkloads: []\n')
        return application, environment

    def test_native_context_uses_project_directory_and_one_fixed_recipe(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            application, environment = self.capture_fixture(root)
            repo = Path(__file__).resolve().parents[2]
            recipe = repo / 'deployments/compose/enforcement-proxy-runtime/compose.yaml'
            environment.write_text(environment.read_text() + 'COMPOSE_FILE=application/compose.yaml\nCOMPOSE_PROJECT_NAME=owner-project\nDOCKER_HOST=tcp://wrong\nPATH=/wrong/bin\nGITHUB_TOKEN=build-only\n')
            with patch.object(controller, 'image_policy_environment', return_value={}), patch.dict(os.environ, {'COMPOSE_FILE': '/wrong/compose.yaml', 'COMPOSE_PROJECT_NAME': 'wrong-project', 'DOCKER_HOST': 'tcp://native', 'PATH': '/native/bin', 'GITHUB_TOKEN': 'caller-build-only'}), patch.object(controller.subprocess, 'run', return_value=SimpleNamespace(returncode=0, stdout='{"name":"owner-project"}')) as run:
                state, entry = controller.capture_context(repo, environment, root)
            self.assertEqual(entry['project_directory'], str(application))
            self.assertEqual(entry['invocation_directory'], str(root))
            self.assertEqual(entry['files'], [str(application / 'compose.yaml'), str(recipe)])
            self.assertEqual(entry['identity_file'], str(root / 'identities.yaml'))
            self.assertNotIn('owner-value', json.dumps(entry))
            self.assertNotIn('/wrong/compose.yaml', run.call_args.args[0])
            self.assertEqual(run.call_args.kwargs['env']['DOCKER_HOST'], 'tcp://native')
            self.assertEqual(run.call_args.kwargs['env']['PATH'], '/native/bin')
            self.assertNotIn('GITHUB_TOKEN', run.call_args.kwargs['env'])
            self.assertEqual(state, root / '.ioc-runtime')
            with patch.object(controller, 'image_policy_environment', return_value={}), patch.dict(os.environ, {}, clear=True), patch.object(controller.subprocess, 'run', return_value=SimpleNamespace(returncode=0, stdout='{"name":"owner-project"}')):
                # Same physical project and env selected from another cwd.
                environment.write_text('RUNTIME_ADAPTER=envoy\nRUNTIME_IDENTITY_FILE=identities.yaml\n')
                _, other = controller.capture_context(repo, environment, application)
            self.assertEqual(entry['installation'], other['installation'])

    def test_enrollment_preserves_other_mas_and_rejects_competing_project(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            def entry(name):
                return {'installation': name, 'project': name, 'project_directory': '/' + name,
                        'environment_file': '/' + name + '/installation.env'}
            first, second = entry('first'), entry('second')
            with controller.enrollment_lock(root):
                path, _ = controller.update_enrollment(root, first)
                controller.update_enrollment(root, second)
                with self.assertRaisesRegex(ValueError, 'already owns'):
                    controller.update_enrollment(root, dict(entry('third'), project='first'))
                _, removed = controller.update_enrollment(root, first, remove=True)
            self.assertEqual(removed, [first])
            self.assertEqual(json.loads(path.read_text())['deployments'], [second])
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertEqual(root.stat().st_mode & 0o777, 0o700)

    def test_unenrollment_with_shared_env_requires_exact_project_scope(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            entries = [{'installation': key, 'project': key, 'project_directory': '/' + key,
                        'environment_file': str(root / 'shared.env')} for key in ('first', 'second')]
            with controller.enrollment_lock(root):
                for entry in entries:
                    path, _ = controller.update_enrollment(root, entry)
            before = path.read_bytes()
            with self.assertRaisesRegex(ValueError, 'several enrolled projects'):
                controller.unenroll(root, root, root / 'shared.env', root, 1)
            self.assertEqual(path.read_bytes(), before)

    def test_invalid_inventory_is_not_replaced_by_fresh_enrollment(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            path = root / 'deployments.json'
            path.write_text('{broken')
            with self.assertRaises(ValueError):
                controller.update_enrollment(root, {})
            self.assertEqual(path.read_text(), '{broken')

    def test_retirement_requires_complete_journal_and_no_owned_pending_entry(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            (root / 'supervisor').mkdir()
            journal = root / 'supervisor/installations.json'
            anchor = root / 'installations/context'
            journal.write_text('{}')
            self.assertFalse(controller.contexts_retired(root, {anchor}))

            complete = {'version': 1, 'configurations': None, 'pending_retirement': None}
            journal.write_text(json.dumps(complete))
            self.assertTrue(controller.contexts_retired(root, {anchor}))
            complete['pending_retirement'] = [{'output_directory': str(anchor / 'changed-owner-id')}]
            journal.write_text(json.dumps(complete))
            self.assertFalse(controller.contexts_retired(root, {anchor}))

    def test_old_active_worker_cannot_satisfy_changed_context_readiness(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            app, environment = self.capture_fixture(root)
            entry = {'version': 1, 'installation': 'stable', 'project': 'travel', 'project_directory': str(app),
                'invocation_directory': str(root), 'files': [str(app / 'compose.yaml'), '/fixed/runtime.yaml'],
                'env_files': [], 'environment_file': str(environment), 'identity_file': str(root / 'identities.yaml'),
                'output_directory': str(root / 'installations/context/stable')}
            output = Path(entry['output_directory'])
            (output / 'control').mkdir(parents=True)
            (output / 'state.json').write_text(json.dumps({'phase': 'Active', 'generation': 'g', 'epoch': 'e'}))
            (output / 'control/control.json').write_text(json.dumps({'generation': 'g', 'epoch': 'e', 'revision': 20,
                'revoked': False, 'expires_at': (datetime.now(timezone.utc) + timedelta(seconds=20)).isoformat()}))
            (root / 'supervisor').mkdir()
            journal = root / 'supervisor/installations.json'
            record = {key: value for key, value in entry.items() if key not in ('environment_file', 'invocation_directory')}
            record.update(adapter='shadi', env_files=[str(environment)])
            journal.write_text(json.dumps({'version': 1, 'configurations': [record], 'pending_retirement': None}))
            self.assertFalse(controller.enrollment_ready(root, entry, 19))
            record['adapter'] = 'envoy'
            journal.write_text(json.dumps({'version': 1, 'configurations': [record], 'pending_retirement': None}))
            self.assertTrue(controller.enrollment_ready(root, entry, 19))
            self.assertFalse(controller.enrollment_ready(root, entry, 20))

    def test_selected_leaf_timeout_leaves_shared_controller_running(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            _, environment = self.capture_fixture(root)
            manifest = root / 'deployments.json'
            manifest.write_text(json.dumps({'version': 1, 'state_directory': str(root / 'supervisor'), 'deployments': [
                {'installation': 'stable', 'environment_file': str(environment), 'output_directory': str(root / 'installations/context/stable')}]}))
            process = Mock(pid=123)
            process.poll.return_value = None
            with patch.object(controller, 'build_controller', return_value='binary-sha'), patch.object(controller, 'docker_engine_id', return_value='engine'), patch.object(controller, 'controller_environment', return_value={}), patch.object(controller.subprocess, 'Popen', return_value=process), patch.object(controller.time, 'monotonic', side_effect=[0, 2]):
                with self.assertRaisesRegex(RuntimeError, 'timeout'):
                    controller.start(root, root / 'controller', manifest, 1, readiness=lambda: False, preserve_on_failure=True)
            process.terminate.assert_not_called()
            self.assertTrue((root / 'controller/controller-process.json').exists())

    def test_same_binary_enrollment_keeps_other_workers_running(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            (root / 'controller').mkdir()
            (root / 'controller/controller-process.json').write_text(json.dumps({'binary_sha256': 'same', 'docker_engine_id': 'engine'}))
            first = {'installation': 'first', 'project': 'first', 'project_directory': '/first', 'environment_file': '/first/env'}
            second = {'installation': 'second', 'project': 'second', 'project_directory': '/second', 'environment_file': '/second/env'}
            with controller.enrollment_lock(root):
                path, _ = controller.update_enrollment(root, first)
            with patch.object(controller, 'process_running', return_value=True), patch.object(controller, 'docker_engine_id', return_value='engine'), patch.object(controller, 'build_controller', return_value='same'), patch.object(controller, 'current_revision', return_value=0), patch.object(controller, 'await_condition'), patch.object(controller, 'start') as start:
                controller.enroll(root, root, second, 1)
            start.assert_not_called()
            self.assertEqual(json.loads(path.read_text())['deployments'], [first, second])

    def test_failed_binary_build_keeps_existing_desired_inventory(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            (root / 'controller').mkdir()
            (root / 'controller/controller-process.json').write_text(json.dumps({'binary_sha256': 'old', 'docker_engine_id': 'engine'}))
            first = {'installation': 'first', 'project': 'first', 'project_directory': '/first', 'environment_file': '/first/env'}
            with controller.enrollment_lock(root):
                path, _ = controller.update_enrollment(root, first)
            before = path.read_bytes()
            with patch.object(controller, 'process_running', return_value=True), patch.object(controller, 'docker_engine_id', return_value='engine'), patch.object(controller, 'build_controller', side_effect=RuntimeError('build failed')), patch.object(controller, 'start') as start:
                with self.assertRaisesRegex(RuntimeError, 'build failed'):
                    controller.enroll(root, root, dict(first, project='changed'), 1)
            self.assertEqual(path.read_bytes(), before)
            start.assert_not_called()

    def test_controller_freezes_selected_context_and_drops_build_token(self):
        with patch.dict(os.environ, {'PATH': '/bin', 'GITHUB_TOKEN': 'build-only'}, clear=True), patch.object(controller.subprocess, 'run', return_value=SimpleNamespace(stdout='selected-context\n')):
            environment = controller.controller_environment(Path('/private/controller'))
        self.assertEqual(environment['DOCKER_CONTEXT'], 'selected-context')
        self.assertNotIn('GITHUB_TOKEN', environment)

    def test_envoy_restart_is_not_blocked_by_unrelated_shadi_tool(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            _, environment = self.capture_fixture(root)
            other = root / 'shadi.env'
            other.write_text('RUNTIME_ADAPTER=shadi\nSHADI_IDENTITY_BINARY=/missing/trusted-host\n')
            entries = [{'installation': name, 'environment_file': str(path),
                        'output_directory': str(root / 'installations' / name / name)}
                       for name, path in (('envoy', environment), ('shadi', other))]
            manifest = root / 'deployments.json'
            manifest.write_text(json.dumps({'version': 1, 'state_directory': str(root / 'supervisor'), 'deployments': entries}))
            process = Mock(pid=123)
            process.poll.return_value = None
            with patch.object(controller, 'build_controller', return_value='sha'), patch.object(controller, 'docker_engine_id', return_value='engine'), patch.object(controller, 'controller_environment', return_value={}), patch.object(controller, 'prepare_identity_tool', side_effect=AssertionError('unrelated tool')), patch.object(controller.subprocess, 'Popen', return_value=process):
                controller.start(root, root / 'controller', manifest, 1, readiness=lambda: True, preserve_on_failure=True, selected=entries[0])
            process.terminate.assert_not_called()

    def test_status_uses_last_known_journal_when_owner_env_disappears(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary).resolve()
            entry = {'installation': 'captured', 'project': 'captured-project', 'project_directory': '/application',
                     'environment_file': str(root / 'gone.env'), 'output_directory': str(root / 'installations/context/captured')}
            controller.update_enrollment(root, entry)
            (root / 'supervisor').mkdir()
            (root / 'supervisor/installations.json').write_text(json.dumps({'version': 1, 'configurations': [
                dict(entry, installation='updated', project='live-project', output_directory=str(root / 'installations/context/updated'))]}))
            row = controller.status_records(root)[0]
            self.assertEqual(row['installation'], 'updated')
            self.assertEqual(row['project'], 'live-project')
            self.assertFalse(row['installation_env_valid'])
            self.assertFalse(row['active'])

    def test_refuses_to_signal_reused_pid(self):
        receipt = {"pid": 999, "argv": ["/demo/ioc-operator", "--platform=docker", "--setup=/demo/setup.json"]}
        with patch.object(controller.subprocess, "run", return_value=SimpleNamespace(returncode=0, stdout="different-process")):
            with self.assertRaisesRegex(ValueError, "different process"):
                controller.is_owned_process(receipt)

    def test_manifest_requires_every_installation_fresh_and_empty_is_not_active(self):
        self.assertFalse(controller.active({"version": 1, "installations": []}))
        with tempfile.TemporaryDirectory() as directory:
            installations = []
            for name in ("first", "second"):
                root = Path(directory).resolve() / name
                (root / "control").mkdir(parents=True)
                (root / "state.json").write_text(json.dumps({"phase": "Active", "generation": "g", "epoch": "e"}))
                (root / "control" / "control.json").write_text(json.dumps({"generation": "g", "epoch": "e", "revoked": False,
                    "revision": 3, "expires_at": (datetime.now(timezone.utc) + timedelta(seconds=20)).isoformat()}))
                installations.append({"installation": name, "output_directory": str(root)})
            manifest = {"version": 1, "installations": installations}
            self.assertTrue(controller.active(manifest, {"first": 1, "second": 2}))
            self.assertFalse(controller.active(manifest, {"first": 1, "second": 3}))
            (Path(installations[0]["output_directory"]) / "control" / "control.json").unlink()
            self.assertFalse(controller.active(manifest, {"first": 1, "second": 2}))

    def test_activation_requires_matching_fresh_control(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            (root / "control").mkdir()
            (root / "state.json").write_text(json.dumps({"phase": "Active", "generation": "g", "epoch": "e"}))
            control = {"generation": "g", "epoch": "e", "revoked": False, "revision": 1,
                       "expires_at": (datetime.now(timezone.utc) + timedelta(seconds=20)).isoformat()}
            path = root / "control" / "control.json"
            path.write_text(json.dumps(control))
            self.assertTrue(controller.active({"output_directory": directory}))
            self.assertFalse(controller.active({"output_directory": directory}, minimum_revision=1))
            for change in ({"revoked": True}, {"epoch": "other"}, {"expires_at": "2000-01-01T00:00:00Z"}):
                path.write_text(json.dumps(dict(control, **change)))
                self.assertFalse(controller.active({"output_directory": directory}))


if __name__ == "__main__":
    unittest.main()
