# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Fail-closed native enrollment and bounded metadata regressions."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('native_storage', ROOT / 'scripts/runtime/native_storage.py')
native = importlib.util.module_from_spec(spec)
spec.loader.exec_module(native)


class NativeStorageTests(unittest.TestCase):
    def test_new_operator_name_preserves_existing_locator_identity(self):
        from types import SimpleNamespace
        with tempfile.TemporaryDirectory() as temporary:
            reader = SimpleNamespace(locator=None)
            with patch.object(native, 'frozen_transport', return_value={}), \
                    patch.object(native, 'command', return_value='engine'), \
                    patch.object(native, 'StateReader', return_value=reader):
                # No native volume exists before this installation enrolls.
                with patch.object(native.NativeController, '_docker', return_value=''):
                    controller = native.NativeController(ROOT, temporary, None)
                self.assertTrue(controller.name.startswith('ioc-enforcement-proxy-operator-'))
                self.assertEqual(controller.project, controller.name)
                self.assertEqual(controller.volume, 'ioc-adapter-state-' + controller.scope[:20])
                reader.locator = {'engine_id': controller.engine, 'scope': controller.scope,
                                  'container': 'ioc-enforcement-proxy-adapter-controller-legacy',
                                  'project': 'existing-stack'}
                restored = native.NativeController(ROOT, temporary, None)
                self.assertEqual(restored.name, 'ioc-enforcement-proxy-adapter-controller-legacy')
                self.assertEqual(restored.project, 'existing-stack')
                restored._configure_identity({})
                self.assertEqual(restored.name, 'ioc-enforcement-proxy-adapter-controller-legacy')

    def test_owner_can_select_controller_container_and_compose_group(self):
        from types import SimpleNamespace
        controller = native.NativeController.__new__(native.NativeController)
        controller.name = 'ioc-enforcement-proxy-operator-01234567890123456789'
        controller.project = controller.name
        controller.reader = SimpleNamespace(locator=None)
        controller._configure_identity({'RUNTIME_CONTROLLER_NAME': 'demo-enforcement-operator',
                                        'RUNTIME_CONTROLLER_PROJECT': 'demo-stack'})
        self.assertEqual(controller.name, 'demo-enforcement-operator')
        self.assertEqual(controller.project, 'demo-stack')

    def test_controller_names_cannot_retarget_existing_native_state(self):
        from types import SimpleNamespace
        for changes in ({'RUNTIME_CONTROLLER_NAME': 'other-controller'},
                        {'RUNTIME_CONTROLLER_PROJECT': 'other-stack'},
                        {'RUNTIME_CONTROLLER_NAME': '../unsafe'},
                        {'RUNTIME_CONTROLLER_PROJECT': 'invalid/project'}):
            controller = native.NativeController.__new__(native.NativeController)
            controller.name, controller.project = 'owned-controller', 'owned-stack'
            controller.reader = SimpleNamespace(locator={'container': 'owned-controller', 'project': 'owned-stack'})
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                controller._configure_identity(changes)
            self.assertEqual((controller.name, controller.project), ('owned-controller', 'owned-stack'))

    def test_selected_compose_group_is_used_by_launcher_and_persisted(self):
        from types import SimpleNamespace
        with tempfile.TemporaryDirectory() as temporary:
            controller = native.NativeController.__new__(native.NativeController)
            controller.root = Path(temporary)
            controller.name, controller.project = 'owned-controller', 'owned-stack'
            controller.scope, controller.engine, controller.volume = 'scope', 'engine', 'owned-volume'
            controller.environment = {}
            def write(path, document):
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(json.dumps(document))
            controller.helpers = SimpleNamespace(atomic_document=write)
            commands = []
            controller._docker = lambda *args, **kwargs: (commands.append(args) or '')
            with patch.object(native.StateReader, '_inspect', return_value={}):
                controller._ensure_container({'container_name': 'owned-controller'}, '/native', 'sha256:image', 501, 20)
            compose = next(args for args in commands if args[0] == 'compose')
            self.assertEqual(compose[1:3], ('--project-name', 'owned-stack'))
            self.assertEqual(controller.reader.locator['project'], 'owned-stack')
            self.assertEqual(controller.reader.locator['container'], 'owned-controller')

    def read(self, root, name):
        return json.loads(subprocess.check_output([sys.executable, '-c', native.READ_METADATA, str(root / name), str(root)]))

    def test_duplicate_or_corrupt_inventory_cannot_be_normalized(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            for raw in ('{"deployments":[{"project":"a"}],"deployments":[]}', '{broken'):
                (root / 'deployments.json').write_text(raw)
                self.assertEqual(self.read(root, 'deployments.json'), {'ok': False, 'missing': False})
            self.assertEqual(self.read(root, 'missing.json'), {'ok': False, 'missing': False})
            (root / 'deployments.json').unlink()
            self.assertEqual(self.read(root, 'deployments.json'), {'ok': False, 'missing': True})

    def test_virgin_proof_rejects_prior_supervisor_or_installation_state(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root / 'storage-owner.json').write_text('{"version":1}')
            self.assertTrue(self.read(root, 'storage-owner.json')['value']['virgin'])
            for name in ('supervisor', 'installations'):
                (root / name).mkdir()
                self.assertFalse(self.read(root, 'storage-owner.json')['value']['virgin'])
                (root / name).rmdir()

    def test_lost_initialized_inventory_requires_recovery_without_publish(self):
        controller = native.NativeController.__new__(native.NativeController)
        controller.scope = 'scope'
        class Reader:
            backend_root = Path('/native')
            def manifest(self):
                raise FileNotFoundError()
            def read_json(self, _):
                return {'version': 1, 'scope': 'scope', 'virgin': False}
        controller.reader = Reader()
        with patch.object(controller, '_publish') as publish:
            with self.assertRaisesRegex(ValueError, 'recovery'):
                controller._manifest()
            publish.assert_not_called()
        controller.reader.read_json = lambda _: {'version': 1, 'scope': 'scope', 'virgin': True}
        self.assertEqual(controller._manifest()['deployments'], [])

    def test_corrupt_manifest_is_never_replaced(self):
        controller = native.NativeController.__new__(native.NativeController)
        class Reader:
            backend_root = Path('/native')
            def manifest(self):
                raise ValueError('corrupt')
        controller.reader = Reader()
        with patch.object(controller, '_publish') as publish:
            with self.assertRaisesRegex(ValueError, 'corrupt'):
                controller._manifest()
            publish.assert_not_called()

    def test_transport_receipt_never_captures_credentials(self):
        with patch.dict(os.environ, {'DOCKER_CONTEXT': 'test', 'DOCKER_AUTH_CONFIG': '{secret}', 'DOCKER_CUSTOM_HEADERS': 'Authorization=secret'}, clear=True):
            self.assertEqual(native.frozen_transport(), {'DOCKER_CONTEXT': 'test'})
        with patch.dict(os.environ, {'DOCKER_HOST': 'tcp://user:secret@engine:2376'}, clear=True):
            with self.assertRaises(ValueError):
                native.frozen_transport()

    def test_missing_locator_cannot_hide_existing_native_inventory(self):
        with tempfile.TemporaryDirectory() as temporary:
            def docker(args, **kwargs):
                if args[0] == 'context':
                    return 'native'
                if args[0] == 'info':
                    return 'engine'
                if args[:2] == ('volume', 'ls'):
                    return 'ioc-adapter-state-existing'
                raise AssertionError(args)
            with patch.object(native, 'command', side_effect=docker):
                with self.assertRaisesRegex(ValueError, 'locator.*recovery'):
                    native.NativeController(ROOT, temporary, object())

    def test_metadata_reader_refuses_signing_keys(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root / 'private-key.json').write_text('{"secret":"value"}')
            result = self.read(root, 'private-key.json')
            self.assertEqual(result, {'ok': False, 'missing': False})

    def test_native_image_policy_registry_slash_and_platform_qualification(self):
        controller = native.NativeController.__new__(native.NativeController)
        seen = []
        controller._docker = lambda *args: (seen.append(args) or json.dumps({'Id': 'sha256:image', 'Config': {'Labels': {native.PLATFORM_LABEL: 'docker'}}}))
        self.assertEqual(controller._image({'RUNTIME_IMAGES': 'pull', 'CF_REGISTRY': 'registry.example/', 'ENFORCEMENT_OPERATOR_TAG': 'v1'}), 'sha256:image')
        self.assertEqual(seen[0][-1], 'registry.example/ioc-scaling-enforcement-proxy-operator-docker:v1')
        controller._docker = lambda *args: '{"Id":"wrong","Config":{}}'
        with self.assertRaisesRegex(ValueError, 'qualified'):
            controller._image({})

    def test_stopped_source_gone_retirement_restarts_before_publication(self):
        from contextlib import nullcontext
        from types import SimpleNamespace
        controller = native.NativeController.__new__(native.NativeController)
        controller.root = Path('/private/launcher')
        entry = {'environment_file': '/gone/project/owner.env', 'project_directory': '/gone/project', 'output_directory': '/native/installations/context/id'}
        controller.reader = SimpleNamespace(backend_root=Path('/native'), read_json=lambda _: {}, locator={'user': '501:20', 'image_id': 'sha256:image', 'service': {'image': 'sha256:image'}})
        controller.helpers = SimpleNamespace(enrollment_lock=lambda _: nullcontext(), contexts_retired=lambda *a, **k: True, load_environment=lambda _: {})
        events = []
        controller._manifest = lambda: {'version': 1, 'state_directory': '/native/supervisor', 'deployments': [entry]}
        controller._volume = lambda *args: ('/native', 501, 20, 0)
        controller._service = lambda *args: {'image': 'sha256:image'}
        controller._ensure_container = lambda *args: events.append('restart')
        controller._publish = lambda value: events.append(('publish', value['deployments']))
        with patch.object(controller, '_base_service', side_effect=AssertionError('source file is gone')):
            controller.unenroll('/gone/project/owner.env', '/gone/project', 1)
        self.assertEqual(events, ['restart', ('publish', [])])

    def test_sibling_mas_keep_readonly_input_mount_scope(self):
        from types import SimpleNamespace
        with tempfile.TemporaryDirectory() as temporary:
            parent = Path(temporary)
            controller = native.NativeController.__new__(native.NativeController)
            controller.root = parent / 'private-state'
            controller.helpers = SimpleNamespace(load_environment=lambda _: {})
            entries = []
            for name in ('mas-a', 'mas-b'):
                directory = parent / name
                directory.mkdir()
                entries.append({'project_directory': str(directory), 'files': [str(directory/'compose.yaml')], 'env_files': [], 'identity_file': str(directory/'identities.yaml'), 'environment_file': str(directory/'owner.env')})
            self.assertEqual(controller._input_roots(entries[:1]), controller._input_roots(entries))
            self.assertEqual(controller._input_roots(entries), [str(parent)])

    def test_removed_controller_reads_only_verified_native_volume(self):
        reader = native.StateReader.__new__(native.StateReader)
        reader.locator = {'engine_id': 'engine', 'scope': 'scope', 'container': 'controller', 'volume': 'volume', 'mountpoint': '/native'}
        reader._environment = lambda: {}
        def docker(args, **kwargs):
            if args[0] == 'info':
                return 'engine'
            if args[0] == 'inspect':
                raise OSError('missing controller')
            if args[0] == 'ps':
                return ''
            if args[:2] == ['volume', 'inspect']:
                return json.dumps({'Mountpoint': '/native', 'Labels': {native.LABEL: 'scope', 'ioc.cisco.com/engine': 'engine'}})
            raise AssertionError(args)
        with patch.object(native, 'command', side_effect=docker):
            self.assertIsNone(reader._inspect(require_container=False))
            with self.assertRaises(OSError):
                reader._inspect()
        reader.locator['scope'] = 'different'
        with patch.object(native, 'command', side_effect=docker):
            with self.assertRaisesRegex(ValueError, 'ownership'):
                reader._inspect(require_container=False)

    def test_stopped_identity_does_not_exec(self):
        reader = native.StateReader.__new__(native.StateReader)
        reader.locator = {'engine_id': 'engine', 'volume': 'volume'}
        reader._inspect = lambda: {'Id': 'container', 'Image': 'image', 'State': {'Running': False}}
        with patch.object(native, 'command', side_effect=AssertionError('must not exec')):
            self.assertEqual(reader.controller_identity()['container_id'], 'container')
            self.assertIsNone(reader.controller_identity()['binary_sha256'])


if __name__ == '__main__':
    unittest.main()
