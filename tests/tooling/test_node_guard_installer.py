# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
import base64
import importlib.util
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('node_guard_install', Path(__file__).resolve().parents[2] / 'deployments/node-guard/install.py')
installer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(installer)

class NodeGuardInstallerTests(unittest.TestCase):
    def test_install_is_idempotent_preserves_primary_and_refreshes_private_token(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            host, binaries, credentials = (root / name for name in ('host', 'bin', 'credentials'))
            for path in (host, binaries, credentials): path.mkdir()
            original = {'cniVersion': '1.0.0', 'name': 'network', 'plugins': [{'type': 'calico'}, {'type': 'istio-cni'}]}
            (host / '10-network.conflist').write_text(json.dumps(original))
            settings, seed, binary, ready = (root / name for name in ('settings.json', 'seed', 'binary', 'ready'))
            settings.write_text(json.dumps({'namespaces': ['team'], 'dns': [], 'transportImages': ['pinned']}))
            seed.write_bytes(base64.b64encode(bytes(32)))
            binary.write_bytes(b'isolated binary fixture')
            (credentials / 'token').write_text('first'); (credentials / 'ca.crt').write_text('ca')
            args = dict(host=host, binary_dir=binaries, settings=settings, credentials=credentials,
                        seed_file=seed, binary=binary, readiness=ready)
            environment = {'CNI_CONFLIST': '10-network.conflist', 'KUBERNETES_SERVICE_HOST': '10.96.0.1', 'GUARD_IMAGE': 'guard-digest'}
            with patch.dict(os.environ, environment):
                installer.reconcile(**args)
                installed = json.loads((host / '10-network.conflist').read_text())
                self.assertEqual(installed['plugins'][:-1], original['plugins'])
                self.assertEqual(installed['plugins'][-1]['type'], 'ioc-node-guard')
                first = (host / '10-network.conflist').read_bytes()
                (credentials / 'token').write_text('renewed')
                installer.reconcile(**args)
                self.assertEqual((host / '10-network.conflist').read_bytes(), first)
                self.assertEqual((host / 'ioc-node-guard/token').read_text(), 'renewed')
                self.assertEqual((host / 'ioc-node-guard/token').stat().st_mode & 0o777, 0o600)
                self.assertEqual(json.loads((host / 'ioc-node-guard/10-network.conflist.before-guard').read_text()), original)
                with patch.dict(os.environ, {'CNI_CONFLIST': '../other.conflist'}):
                    with self.assertRaises(ValueError): installer.reconcile(**args)
                self.assertEqual((host / '10-network.conflist').read_bytes(), first)
