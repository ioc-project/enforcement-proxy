# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Cluster claim API races and the no-host-write boundary, with an in-memory API."""
from concurrent.futures import ThreadPoolExecutor
from io import BytesIO
import json
import os
from pathlib import Path
import tempfile
import threading
import unittest
from unittest.mock import patch
from urllib.error import HTTPError

if __package__:
    from . import test_node_guard_installer as fixtures
else:
    import test_node_guard_installer as fixtures

installer = fixtures.installer


class ClaimAPITests(unittest.TestCase):
    def setUp(self):
        self.stored = None
        self.lock = threading.Lock()
        self.requests = []

    def api(self, request, *, context, timeout):
        self.assertEqual(timeout, 5)
        self.assertEqual(request.headers['Authorization'], 'Bearer token')
        with self.lock:
            self.requests.append(request.get_method())
            if request.get_method() == 'POST':
                self.assertTrue(request.full_url.endswith('/leases'))
                if self.stored is not None:
                    raise HTTPError(request.full_url, 409, 'Conflict', {}, None)
                self.stored = json.loads(request.data)
            elif self.stored is None:
                raise HTTPError(request.full_url, 404, 'Not found', {}, None)
            return BytesIO(json.dumps(self.stored).encode())

    def test_two_releases_on_different_nodes_have_one_cluster_owner(self):
        with tempfile.TemporaryDirectory() as directory:
            first, second = Path(directory) / 'one', Path(directory) / 'two'
            first.mkdir(); second.mkdir()
            host_a, a, env = fixtures.NodeGuardInstallerTests.installation(first)
            host_b, b, _ = fixtures.NodeGuardInstallerTests.installation(second)
            b['settings'].write_text('{"owner":"operator/other","namespaces":["other"]}')
            before = {host: fixtures.NodeGuardInstallerTests.installed_files(host, args['binary_dir'])
                      for host, args in ((host_a, a), (host_b, b))}
            barrier = threading.Barrier(2)

            def install(args):
                barrier.wait(timeout=5)
                try:
                    installer.reconcile(**args)
                    return args
                except ValueError:
                    return None

            with patch.dict(os.environ, env), patch.object(installer.ssl, 'create_default_context') as tls, \
                    patch.object(installer, 'urlopen', side_effect=self.api), ThreadPoolExecutor(2) as pool:
                results = list(pool.map(install, (a, b)))
                winners = [args for args in results if args]
                self.assertEqual(len(winners), 1)
                winner = winners[0]
                loser = b if winner is a else a
                self.assertEqual(fixtures.NodeGuardInstallerTests.installed_files(loser['host'], loser['binary_dir']),
                                 before[loser['host']])
                owner = json.loads(winner['settings'].read_text())['owner']
                self.assertEqual(self.stored['spec'], {'holderIdentity': owner})
                # The winning release can converge every node; the loser wrote nothing.
                loser['settings'].write_bytes(winner['settings'].read_bytes())
                installer.reconcile(**loser)
                for host in (host_a, host_b):
                    self.assertEqual(json.loads((host / 'ioc-node-guard/owner.json').read_text())['owner'], owner)
                self.assertEqual(tls.call_args.kwargs['cafile'], str(loser['credentials'] / 'ca.crt'))

    def test_create_conflict_reads_existing_owner_without_reassigning(self):
        with tempfile.TemporaryDirectory() as directory:
            _, args, env = fixtures.NodeGuardInstallerTests.installation(Path(directory))
            self.stored = {'metadata': {'name': 'ioc-node-guard-owner', 'namespace': 'kube-system'},
                           'spec': {'holderIdentity': 'operator/other'}}
            conflict = HTTPError('https://api', 409, 'Conflict', {}, None)
            missing = HTTPError('https://api', 404, 'Not found', {}, None)
            with patch.dict(os.environ, env), patch.object(installer.ssl, 'create_default_context'), \
                    patch.object(installer, 'urlopen', side_effect=[missing, conflict, BytesIO(json.dumps(self.stored).encode())]) as api:
                with self.assertRaisesRegex(ValueError, 'cluster claim belongs'):
                    installer.claim_cluster('operator/demo', args['credentials'])
                self.assertEqual([call.args[0].get_method() for call in api.call_args_list], ['GET', 'POST', 'GET'])

    def test_unreadable_or_untrusted_claim_fails_closed(self):
        for value in (b'{}', b'not json', b'x' * 65537):
            with self.subTest(value=value[:20]), tempfile.TemporaryDirectory() as directory:
                host, args, env = fixtures.NodeGuardInstallerTests.installation(Path(directory))
                before = fixtures.NodeGuardInstallerTests.installed_files(host, args['binary_dir'])
                with patch.dict(os.environ, env), patch.object(installer.ssl, 'create_default_context'), \
                        patch.object(installer, 'urlopen', return_value=BytesIO(value)):
                    with self.assertRaises(ValueError):
                        installer.reconcile(**args)
                self.assertEqual(fixtures.NodeGuardInstallerTests.installed_files(host, args['binary_dir']), before)
