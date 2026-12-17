# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Both native demos retain registry blobs without overlapping host-port upgrades."""
from pathlib import Path
import shutil
import subprocess
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]


@unittest.skipUnless(shutil.which('helm'), 'Helm is required for local chart contract checks')
class NativeRegistryTest(unittest.TestCase):
    def render(self, demo, *arguments):
        result = subprocess.run([
            'helm', 'template', 'registry-test',
            str(ROOT / 'qualification/mini-kube' / demo / 'helm'),
            '--set', 'stack.enabled=false', *arguments,
        ], check=True, capture_output=True, text=True)
        return {item['kind']: item for item in yaml.safe_load_all(result.stdout)
                if item and item['metadata']['name'] ==
                ('demo-registry' if item['kind'] == 'PersistentVolumeClaim' else 'ioc-demo-registry')}

    def test_bounded_resources_persistent_blobs_and_nonoverlapping_upgrade(self):
        for demo in ('noa', 'example-mas'):
            with self.subTest(demo=demo):
                objects = self.render(demo)
                deployment = objects['Deployment']['spec']
                self.assertEqual(deployment['replicas'], 1)
                self.assertEqual(deployment['strategy'], {'type': 'Recreate'})
                pod = deployment['template']['spec']
                self.assertTrue(pod['hostNetwork'])
                container = pod['containers'][0]
                self.assertEqual(container['resources']['requests']['memory'], '128Mi')
                self.assertEqual(container['resources']['limits']['memory'], '512Mi')
                self.assertIn({'name': 'data', 'mountPath': '/var/lib/registry'}, container['volumeMounts'])
                self.assertIn({'name': 'data', 'persistentVolumeClaim': {'claimName': 'demo-registry'}}, pod['volumes'])
                claim = objects['PersistentVolumeClaim']
                self.assertEqual(claim['metadata']['namespace'], objects['Deployment']['metadata']['namespace'])
                self.assertEqual(claim['metadata']['annotations']['helm.sh/resource-policy'], 'keep')
                self.assertEqual(claim['spec']['accessModes'], ['ReadWriteOnce'])
                self.assertEqual(claim['spec']['resources']['requests']['storage'], '20Gi')

    def test_owner_resource_and_storage_overrides(self):
        for demo in ('noa', 'example-mas'):
            with self.subTest(demo=demo):
                objects = self.render(demo,
                    '--set', 'registry.resources.limits.memory=1Gi',
                    '--set', 'registry.persistence.resources.requests.storage=30Gi',
                    '--set', 'registry.persistence.storageClassName=custom')
                pod = objects['Deployment']['spec']['template']['spec']
                self.assertEqual(pod['containers'][0]['resources']['limits']['memory'], '1Gi')
                claim = objects['PersistentVolumeClaim']['spec']
                self.assertEqual(claim['resources']['requests']['storage'], '30Gi')
                self.assertEqual(claim['storageClassName'], 'custom')

    def test_disabled_registry_creates_no_resources(self):
        for demo in ('noa', 'example-mas'):
            with self.subTest(demo=demo):
                self.assertEqual(self.render(demo, '--set', 'registry.enabled=false'), {})


if __name__ == '__main__':
    unittest.main()
