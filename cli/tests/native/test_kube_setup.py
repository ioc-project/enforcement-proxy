# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Minikube owns setup inputs independently of the Docker demo."""
import importlib.util
import json
import os
import subprocess
import tempfile
import shutil
from string import Template
import yaml
from pathlib import Path
import sys
import unittest
from unittest.mock import Mock, patch


from native.fixture import ROOT
ROOT = ROOT
DEMO = ROOT / 'demos/mini-kube/noa'
sys.path.insert(0, str(DEMO / 'runtime'))


def module(name):
    spec = importlib.util.spec_from_file_location('isolated_minikube_' + name,
                                               DEMO / 'runtime' / (name + '.py'))
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


class SetupOwnershipTest(unittest.TestCase):

    def test_default_environment_does_not_read_docker_demo_environment(self):
        settings = module('settings')
        with patch.object(settings, 'load_dotenv', return_value={}) as load:
            settings.environment(environ={'DEMO_CFN_DEPLOYMENT_ROOT': '/fixture/cf'})
        self.assertEqual(load.call_args.args[0],
                         [DEMO / 'config/.env'])

    def test_native_management_client_consumes_only_minikube_configuration(self):
        onboarding = module('onboarding')
        self.assertEqual(Path(onboarding.provisioner.__file__), DEMO / 'bootstrap/provision.py')
        with patch.object(onboarding.bootstrap, 'load_config') as load:
            onboarding.config()
        load.assert_called_once_with(DEMO / 'config/bootstrap.json')

    def test_provisioning_uses_native_scope_policy_and_stable_management_origin(self):
        onboarding = module('onboarding')
        cluster = Mock(context='ioc-noa-fixture')
        cluster.forward.return_value.__enter__ = Mock(return_value='http://127.0.0.1:49871')
        cluster.forward.return_value.__exit__ = Mock(return_value=False)
        for adapter in ('envoy','shadi'):
            with patch.object(onboarding, 'bind'), patch.object(onboarding.provisioner, 'provision', return_value='canonical') as provision:
                self.assertEqual(onboarding.prepare(cluster, 'ioc-noa-demo', '/fixture/artifacts', adapter, {}), 'canonical')
            args, kwargs = provision.call_args
            self.assertEqual(args[2], 'ioc-noa-demo')
            self.assertEqual(args[3], '/fixture/artifacts')
            self.assertEqual(kwargs['management_origin'], 'kubernetes:ioc-noa-fixture/namespace:ioc-noa-demo/service:ioc-scale-cf-mgmt-svc:9000')
            self.assertTrue(kwargs['defer_ce_association'])
            self.assertEqual(kwargs['ce_template_path'], DEMO/'helm/files/provision-policy.json')
            policy=json.loads(kwargs['ce_template_path'].read_text())
            self.assertTrue(any(rule['id']=='NOA_INGRESS' for rule in policy['rules']))


    def test_blank_owner_recovery_setting_means_fresh_provisioning(self):
        onboarding = module('onboarding')
        settings = module('settings')
        cluster = Mock(context='ioc-noa-recovery')
        cluster.forward.return_value.__enter__ = Mock(return_value='http://127.0.0.1:49871')
        cluster.forward.return_value.__exit__ = Mock(return_value=False)
        with tempfile.TemporaryDirectory() as temporary:
            owner = Path(temporary) / 'native.env'
            owner.write_text('DEMO_RECOVER_MAS_ID=\n')
            env = settings.environment(owner, {})
            self.assertEqual(env['DEMO_RECOVER_MAS_ID'], '')
            for adapter in ('envoy', 'shadi'):
                with patch.object(onboarding, 'bind'), \
                     patch.object(onboarding.provisioner, 'provision', return_value='created') as provision:
                    onboarding.prepare(cluster, 'ioc-noa-demo', temporary, adapter, env)
                self.assertIsNone(provision.call_args.kwargs['recover_mas_id'])
            with patch.object(onboarding, 'bind'), \
                 patch.object(onboarding.provisioner, 'provision', return_value='recovered') as provision:
                onboarding.prepare(cluster, 'ioc-noa-demo', temporary, 'envoy',
                                   {'DEMO_RECOVER_MAS_ID': 'exact-canonical-mas'})
            self.assertEqual(provision.call_args.kwargs['recover_mas_id'], 'exact-canonical-mas')
            with patch.object(onboarding, 'bind'), \
                 self.assertRaisesRegex(onboarding.provisioner.ProvisioningError,
                                        'exact canonical MAS ID'):
                onboarding.prepare(cluster, 'ioc-noa-demo', temporary, 'envoy',
                                   {'DEMO_RECOVER_MAS_ID': '  '})

    def test_native_demo_renders_when_docker_demo_is_absent(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            native = root / 'demos/mini-kube/noa'
            shutil.copytree(DEMO, native, ignore=shutil.ignore_patterns(
                '.local', '__pycache__', 'node_modules', '.env', 'dist'))
            shutil.copytree(ROOT / 'scripts/lib', root / 'scripts/lib')
            self.assertFalse((root / 'demos/docker-compose').exists())
            self.assertFalse(any(path.is_symlink() for path in native.rglob('*')))
            for adapter in ('envoy', 'shadi'):
                env = {'PATH': os.environ['PATH'], 'DEMO_ADAPTER': adapter,
                       'NOA_K8S_LLM_ENV': '/absent/native.env'}
                result = subprocess.run([sys.executable, str(native / 'runtime/run.py'),
                                         'template'], env=env, capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                objects = json.loads(result.stdout)['items']
                self.assertTrue(any(o['kind'] == 'Deployment' for o in objects))
            helper = """import sys
from pathlib import Path
sys.path.insert(0, sys.argv[1])
import onboarding, shadi
assert Path(onboarding.provisioner.__file__).is_relative_to(Path(sys.argv[1]).resolve().parent)
assert shadi.build_inputs('mas:pinned')['shadi-mas']['context'] == Path(sys.argv[1]).resolve().parent / 'application'
"""
            result = subprocess.run([sys.executable, '-c', helper, str(native / 'runtime')],
                                    capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)

    def test_both_adapters_render_without_docker_setup_files(self):
        original_read = Path.read_text
        docker_demo = ROOT / 'demos/docker-compose/noa'

        def read(path, *args, **kwargs):
            if path.is_relative_to(docker_demo):
                raise AssertionError('Minikube read Docker setup: ' + str(path.relative_to(ROOT)))
            return original_read(path, *args, **kwargs)

        with patch.object(Path, 'read_text', read):
            values = module('chart_values')
            for adapter in ('envoy', 'shadi'):
                with self.subTest(adapter=adapter):
                    rendered = values.values(mas_id='fixture-mas', env={'DEMO_ADAPTER': adapter})
                    self.assertIn('config.json', rendered['configs'])
                    self.assertTrue(rendered['workloads'])




if __name__ == '__main__':
    unittest.main()
