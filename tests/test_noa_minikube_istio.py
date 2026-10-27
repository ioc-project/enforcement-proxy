"""Istio re-runs respect official Helm ownership, including objects without rev labels."""
import importlib.util
import json
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('demo_istio', ROOT / 'demos/mini-kube/noa/runtime/helm_deploy.py')
helm = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helm)


class IstioOwnershipTest(unittest.TestCase):
    def run_install(self, annotations):
        desired = {'apiVersion': 'v1', 'kind': 'ServiceAccount',
                   'metadata': {'name': 'istiod-noa', 'namespace': 'istio-system'}}
        live = desired | {'metadata': desired['metadata'] | {'annotations': annotations,
                           'labels': {'app.kubernetes.io/managed-by': 'Helm'}}}
        class Cluster:
            context = 'ioc-istio-qualification'
            def kubectl(self, *args, **kwargs):
                if args[0] == 'get' and args[1] == 'crd':
                    return 'existing-crd'
                if args[0] == 'create':
                    return json.dumps(desired)
                if 'patch' in args:
                    raise AssertionError('must not re-adopt a Helm-owned object')
                return json.dumps(live)
        commands = []
        def command(*args, **kwargs):
            commands.append(args)
            if args[:2] == ('helm', 'version'):
                return 'v4.0.0'
            return ''
        helm.install_istio(Cluster(), command)
        return commands

    def test_rerun_accepts_own_helm_objects_without_revision_label(self):
        commands = self.run_install({'meta.helm.sh/release-name': 'istio-noa',
                                     'meta.helm.sh/release-namespace': 'istio-system'})
        self.assertTrue(any(args[:4] == ('helm', 'upgrade', '--install', 'istio-noa') for args in commands))

    def test_foreign_release_is_never_adopted(self):
        with self.assertRaises(ValueError):
            self.run_install({'meta.helm.sh/release-name': 'other',
                              'meta.helm.sh/release-namespace': 'istio-system'})

    def test_same_release_name_in_another_namespace_is_not_ours(self):
        with self.assertRaises(ValueError):
            self.run_install({'meta.helm.sh/release-name': 'istio-noa',
                              'meta.helm.sh/release-namespace': 'other'})
