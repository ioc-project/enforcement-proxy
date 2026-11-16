# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Public setup choices and upstream installation boundaries."""
from pathlib import Path
import tempfile
import unittest
from ioc_scaling.config import Config, initialize
from ioc_scaling.errors import SetupError
from ioc_scaling.profiles import initialize_profile, ProfileSetup

SOURCE = Path(__file__).parent / 'fixtures/noa-source'

class AlignmentTest(unittest.TestCase):
    def test_openshell_generic_compose_configuration(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'setup.yaml'
            initialize(path, 'openshell', 'docker-compose')
            self.assertEqual(Config.load(path).data['adapter'], 'openshell')

    def test_openshell_kubernetes_is_rejected_without_writing_inputs(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'setup.yaml'
            with self.assertRaisesRegex(SetupError, 'Docker Compose only'):
                initialize(path, 'openshell', 'kubernetes')
            self.assertEqual(list(Path(tmp).iterdir()), [])

    def test_openshell_noa_plan_uses_native_setup_without_creating_runtime(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'setup.yaml'
            initialize_profile(path, profile='noa', source=SOURCE, adapter='openshell',
                               infra='docker-compose', images='pull', build=False)
            config = Config.load(path)
            self.assertEqual(ProfileSetup(config).plan()['adapter'], 'openshell')
            self.assertFalse(config.state.exists())

    def test_openshell_noa_external_identity_is_not_a_supported_native_flow(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'setup.yaml'
            with self.assertRaisesRegex(SetupError, 'native registration'):
                initialize_profile(path, profile='noa', source=SOURCE, adapter='openshell',
                                   infra='docker-compose', mas='existing')
            self.assertEqual(list(Path(tmp).iterdir()), [])

    def test_openshell_preparation_is_packaged_and_keeps_native_state_scope(self):
        from ioc_scaling.profile_runtime import materialize
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'setup.yaml'
            initialize_profile(path, profile='noa', source=SOURCE, adapter='openshell',
                               infra='docker-compose', images='pull', build=False)
            setup = ProfileSetup(Config.load(path))
            view = materialize(setup, Path(tmp) / 'view', readonly=True)
            preparation = view / 'demos/docker-compose/noa/openshell/setup.py'
            self.assertTrue(preparation.is_file())
            self.assertFalse(preparation.is_symlink())
            self.assertEqual((view / 'demos/docker-compose/noa/.local').readlink(),
                             (SOURCE / 'demos/docker-compose/noa/.local').absolute())

    def test_refreshing_legacy_openshell_view_never_overwrites_application_source(self):
        from ioc_scaling.profile_runtime import materialize
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'setup.yaml'
            initialize_profile(path, profile='noa', source=SOURCE, adapter='openshell',
                               infra='docker-compose', images='pull', build=False)
            setup = ProfileSetup(Config.load(path))
            source = SOURCE / 'demos/docker-compose/noa/openshell'
            original = (source / 'setup.py').read_bytes()
            view = Path(tmp) / 'view'
            legacy = view / 'demos/docker-compose/noa/openshell'
            legacy.parent.mkdir(parents=True)
            legacy.symlink_to(source.absolute(), target_is_directory=True)
            materialize(setup, view, readonly=True)
            self.assertFalse(legacy.is_symlink())
            self.assertEqual((source / 'setup.py').read_bytes(), original)
