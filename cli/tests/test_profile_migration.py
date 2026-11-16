# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

import importlib.util
import os
from pathlib import Path
import tempfile
import unittest

from ioc_scaling.config import Config
from ioc_scaling.profiles import initialize_profile, ProfileSetup
from ioc_scaling.profile_runtime import materialize, invocation
from ioc_scaling.resources import ASSETS, PROXY

SOURCE = Path(__file__).parent / 'fixtures/noa-source'


def module(path, name):
    spec = importlib.util.spec_from_file_location(name, path)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


class MigrationTest(unittest.TestCase):
    def compose_fixture(self, root):
        cf = root / 'original-cf'; cf.mkdir()
        (cf / 'docker-compose.yml').write_text('services: {}\n')
        (cf / '.env').write_text('CFN_NAME=owned-cfn\n')
        extra = root / 'owner-override.yaml'; extra.write_text('services: {}\n')
        files = [cf / 'docker-compose.yml', SOURCE.resolve() / 'demos/docker-compose/noa/compose/compose.yaml',
                 SOURCE.resolve() / 'demos/docker-compose/noa/compose/compose.envoy.yaml', extra]
        owner = root / 'owner.env'
        owner.write_text('RUNTIME_ADAPTER=envoy\nCOMPOSE_FILE=' + os.pathsep.join(map(str, files)) + '\nCOMPOSE_ENV_FILES=' + str(cf / '.env') + '\n')
        config = root / 'setup.yaml'
        initialize_profile(config, profile='noa', source=SOURCE, adapter='envoy', infra='docker-compose', env_file=owner)
        setup = ProfileSetup(Config.load(config))
        view = root / 'view';materialize(setup, view, readonly=True)
        helper = module(view / 'scripts/demos/configure_noa.py', 'migration_configuration')
        return setup, view, helper, cf, owner, extra

    def test_both_components_of_existing_enrollment_key_are_preserved(self):
        with tempfile.TemporaryDirectory() as tmp:
            setup, view, helper, cf, owner, extra = self.compose_fixture(Path(tmp).resolve())
            argv, env = invocation(setup, 'up', view)
            context = helper.configure(owner, view, env['DEMO_CFN_DEPLOYMENT_ROOT'], 'envoy', preview=True)
            runtime = module(PROXY / 'scripts/runtime/adapter_controller.py', 'migration_runtime')
            before = {'project_directory': str(cf), 'environment_file': str(owner)}
            after = {'project_directory': str(Path(context['COMPOSE_FILE'].split(os.pathsep)[0]).parent), 'environment_file': env['DEMO_ENV_FILE']}
            self.assertEqual(runtime.enrollment_key(before), runtime.enrollment_key(after))

    def test_migration_keeps_the_owners_extra_compose_files(self):
        from unittest.mock import patch
        with tempfile.TemporaryDirectory() as tmp:
            setup, view, helper, cf, owner, extra = self.compose_fixture(Path(tmp).resolve())
            with patch.dict(os.environ, {'IOC_SETUP_SOURCE_ROOT': str(SOURCE.resolve())}):
                context = helper.configure(owner, view, cf, 'envoy', preview=True)
            self.assertEqual(context['COMPOSE_FILE'].split(os.pathsep)[-1], str(extra))

    def test_native_minikube_context_is_reused_and_legacy_context_is_supported(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for context in ('ioc-noa-existing', 'ioc-istio-qualification'):
                owner = root / (context + '.env');owner.write_text('NOA_K8S_PROFILE=' + context + '\n')
                path = root / (context + '.yaml')
                initialize_profile(path, profile='noa', source=SOURCE, adapter='envoy', infra='kubernetes', env_file=owner)
                self.assertEqual(Config.load(path).data['kubernetes']['context'], context)

    def test_starting_ce_cannot_reconcile_external_cf_dependencies(self):
        from native.test_launcher import DemoLauncherTest
        harness = DemoLauncherTest()
        harness.setUp(); self.addCleanup(harness.doCleanups)
        fixture, url = harness.management()
        result = harness.run_demo('up', DEMO_MGMT_URL=url, IOC_SETUP_PLATFORM_MODE='external')
        self.assertEqual(result.returncode, 0, result.stderr)
        launches = [call for call in harness.calls() if 'up' in call and call[-1] == 'ioc-scale-cf-demo-ce']
        self.assertTrue(launches)
        self.assertTrue(all('--no-deps' in call for call in launches), launches)
        self.assertFalse(any(call[-1] == 'ioc-scale-db' and 'up' in call for call in harness.calls()))
