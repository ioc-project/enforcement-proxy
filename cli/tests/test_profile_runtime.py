# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from ioc_scaling.config import Config
from ioc_scaling.profiles import initialize_profile, ProfileSetup

SOURCE = Path(__file__).parent / 'fixtures/noa-source'


class ProfileRuntimeTest(unittest.TestCase):
    def configured(self, tmp, **kwargs):
        path = Path(tmp) / 'setup.yaml'
        initialize_profile(path, profile='noa', source=SOURCE, adapter=kwargs.pop('adapter', 'envoy'),
                           infra=kwargs.pop('infra', 'docker-compose'), build=False,
                           input_values={'AI_GATEWAY_BASE_URL': 'https://gateway.test/v1',
                                         'AI_GATEWAY_API_KEY': 'private-test-key'}, **kwargs)
        return ProfileSetup(Config.load(path))

    def test_materialized_runtime_has_no_dependency_on_demo_setup_sources(self):
        from ioc_scaling.profile_runtime import materialize
        with tempfile.TemporaryDirectory() as tmp:
            setup = self.configured(tmp)
            target = Path(tmp) / 'native'
            materialize(setup, target, readonly=True)
            self.assertTrue((target / 'scripts/demos/demo.sh').is_file())
            self.assertTrue((target / 'demos/mini-kube/noa/runtime/activation.py').is_file())
            self.assertTrue((target / 'demos/docker-compose/noa/bootstrap/provision.py').is_file())
            self.assertFalse((SOURCE / 'scripts/demos/demo.sh').exists())
            self.assertFalse((SOURCE / 'demos/mini-kube/noa/runtime').exists())
            self.assertFalse(setup.config.state.exists())
            self.assertTrue((target / 'platform/docker-compose.yml').is_file())

    def test_invocation_scopes_native_choices_and_clears_stale_shell_overrides(self):
        from ioc_scaling.profile_runtime import invocation
        with tempfile.TemporaryDirectory() as tmp:
            setup = self.configured(tmp, adapter='shadi')
            with patch.dict(os.environ, {'DEMO_IDENTITY_FILE': '/foreign/ids', 'DEMO_COMPOSE_OVERRIDE': '/foreign/compose',
                                         'RUNTIME_ENV': '/foreign/env', 'DEMO_BOOTSTRAP': 'no',
                                         'OPENSHELL_GATEWAY': 'foreign-gateway', 'NOA_OPENSHELL_STATE_DIRECTORY': '/foreign/state'}):
                argv, env = invocation(setup, 'up', Path(tmp) / 'view')
            self.assertNotIn('OPENSHELL_GATEWAY', env)
            self.assertNotIn('NOA_OPENSHELL_STATE_DIRECTORY', env)
            self.assertNotIn('DEMO_IDENTITY_FILE', env)
            self.assertNotIn('DEMO_COMPOSE_OVERRIDE', env)
            self.assertNotEqual(env.get('RUNTIME_ENV'), '/foreign/env')
            self.assertEqual(env['DEMO_BOOTSTRAP'], 'yes')
            self.assertEqual(env['DEMO_ADAPTER'], 'shadi')
            self.assertIn('up', argv)
            self.assertNotIn('private-test-key', ' '.join(argv))

    def test_noa_platform_materializes_complete_shared_inputs_with_its_native_recipe(self):
        import shutil
        from ioc_scaling.profile_runtime import materialize
        from ioc_scaling.resources import ASSETS
        with tempfile.TemporaryDirectory() as tmp:
            setup = self.configured(tmp)
            assets = Path(tmp) / 'assets'
            shutil.copytree(ASSETS, assets)
            for path in (assets / 'noa-platform').rglob('*'):
                if path.is_file() and path.name != 'docker-compose.yml':
                    path.unlink()
            with patch('ioc_scaling.profile_runtime.ASSETS', assets), patch('ioc_scaling.resources.ASSETS', assets):
                view = materialize(setup, Path(tmp) / 'view', readonly=True)
            for source in (ASSETS / 'platform').rglob('*'):
                if source.is_file():
                    relative = source.relative_to(ASSETS / 'platform')
                    deployed = view / 'platform' / relative
                    self.assertTrue(deployed.is_file(), str(relative) + ' missing from materialized NOA platform')
                    expected = ASSETS / 'noa-platform/docker-compose.yml' if relative.as_posix() == 'docker-compose.yml' else source
                    self.assertEqual(deployed.read_bytes(), expected.read_bytes())

    def test_external_platform_and_no_ce_are_not_mutation_phases(self):
        from ioc_scaling.profile_runtime import invocation
        with tempfile.TemporaryDirectory() as tmp:
            setup = self.configured(tmp, platform='external', ce='none')
            argv, env = invocation(setup, 'up', Path(tmp) / 'view')
            self.assertEqual(env['IOC_SETUP_PLATFORM_MODE'], 'external')
            self.assertEqual(env['IOC_SETUP_CE_MODE'], 'none')


if __name__ == '__main__':
    unittest.main()

class NativeRenderingTest(unittest.TestCase):
    def test_all_four_profiles_render_without_the_original_setup_scripts(self):
        from ioc_scaling.profile_runtime import materialize, invocation
        import shutil
        docker = shutil.which('docker') or '/usr/local/bin/docker'
        helm = shutil.which('helm') or '/opt/homebrew/bin/helm'
        if not Path(docker).is_file() or not Path(helm).is_file():
            self.skipTest('native rendering requires Docker CLI and Helm; no daemon or cluster is used')
        with tempfile.TemporaryDirectory() as tmp:
            for adapter in ('envoy', 'shadi'):
                for infra in ('docker-compose', 'kubernetes'):
                    directory = Path(tmp) / (adapter + '-' + infra)
                    path = directory / 'setup.yaml'
                    initialize_profile(path, profile='noa', source=SOURCE, adapter=adapter, infra=infra, build=False,
                                       input_values={'AI_GATEWAY_BASE_URL': 'https://gateway.test/v1', 'AI_GATEWAY_API_KEY': 'private-test-key'})
                    setup = ProfileSetup(Config.load(path))
                    view = directory / 'view'
                    materialize(setup, view, readonly=True)
                    argv, env = invocation(setup, 'config', view)
                    env['PATH'] = str(Path(docker).parent) + ':' + str(Path(helm).parent) + ':' + env['PATH']
                    result = subprocess.run(argv, env=env, capture_output=True, text=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertNotIn('private-test-key', result.stdout)
                    self.assertIn('noa', result.stdout)
                    self.assertFalse(setup.config.state.exists())

class OwnerMigrationTest(unittest.TestCase):
    def test_existing_owner_environment_keeps_its_runtime_enrollment_key(self):
        from ioc_scaling.profile_runtime import prepare_owner, invocation
        from ioc_scaling.operations import literal_env
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp).resolve()
            owner = root / 'original.env'
            owner.write_text("# preserve this\nAI_GATEWAY_BASE_URL='https://gateway.test/v1'\nAI_GATEWAY_API_KEY='key\\with\\slashes'\nNOA_LLM_MODEL=model\nRUNTIME_STATE_DIRECTORY=/owned/runtime\n")
            original = owner.read_bytes()
            config = root / 'setup.yaml'
            initialize_profile(config, profile='noa', source=SOURCE, adapter='shadi', infra='docker-compose', env_file=owner)
            setup = ProfileSetup(Config.load(config))
            self.assertEqual(owner.read_bytes(), original)
            view = root / 'view'; view.mkdir()
            preview = prepare_owner(setup, view, readonly=True)
            self.assertEqual(owner.read_bytes(), original)
            actual = prepare_owner(setup, view, readonly=False)
            self.assertEqual(actual, owner)
            self.assertEqual(literal_env(actual)['AI_GATEWAY_API_KEY'], r'key\with\slashes')
            argv, env = invocation(setup, 'up', view, owner=actual)
            self.assertEqual(env['DEMO_ENV_FILE'], str(owner))
            self.assertEqual(literal_env(actual)['RUNTIME_STATE_DIRECTORY'], '/owned/runtime')
