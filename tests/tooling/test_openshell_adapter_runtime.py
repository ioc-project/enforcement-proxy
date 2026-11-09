# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Offline OpenShell packaging/client/relay checks; never mutate a live stack."""
import hashlib
from io import BytesIO
import importlib.util
from pathlib import Path
import socketserver
import tarfile
import tempfile
import unittest
from unittest.mock import MagicMock, patch

import yaml

ROOT = Path(__file__).resolve().parents[2]


def module(name, path):
    spec = importlib.util.spec_from_file_location(name, ROOT / path)
    value = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(value)
    return value


INSTALLER = module('openshell_cli_installer', 'scripts/runtime/install_openshell_cli.py')
TUNNELS = module('openshell_adapter_tunnels', 'scripts/runtime/openshell_tunnels.py')


class OpenShellAdapterRuntimeTests(unittest.TestCase):
    def test_relay_bounds_idle_connections_without_cutting_off_native_agent_turns(self):
        request, upstream = MagicMock(), MagicMock()
        server = MagicMock(targets=[30000], next_target=0)
        connection = object.__new__(TUNNELS.Connection)
        connection.server, connection.request = server, request
        upstream.__enter__.return_value = upstream
        with patch.object(TUNNELS.socket, 'create_connection', return_value=upstream), \
                patch.object(TUNNELS.select, 'select', return_value=([], [], [])) as select:
            connection.handle()
        self.assertEqual(TUNNELS.IDLE_TIMEOUT_SECONDS, 300)
        select.assert_called_once_with([request, upstream], [], [], 300)

    def test_client_tmpfs_options_are_one_absolute_mount(self):
        recipe = yaml.safe_load((ROOT / 'deployments/compose/enforcement-proxy-runtime/compose.yaml').read_text())
        self.assertEqual(recipe['services']['openshell-client']['tmpfs'],
                         ['/tmp:rw,noexec,nosuid,size=32m,mode=1777'])

    def test_cli_release_checksums_are_fixed_for_both_linux_targets(self):
        self.assertEqual(INSTALLER.VERSION, '0.1.6')
        self.assertEqual(INSTALLER.REVISION, 'ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47')
        self.assertEqual(set(INSTALLER.CHECKSUMS), {'amd64', 'arm64'})
        self.assertEqual(INSTALLER.CHECKSUMS['amd64'][1], '2951c67366f3e3584ed9cec8d49b9f0b0eefc8cacea8b0582ac164590492f136')
        self.assertEqual(INSTALLER.CHECKSUMS['arm64'][1], '259452a6065c4f76e71884b84e8696cc0fec2f8a832891d333f268ca7bb55a21')

    def test_cli_installer_verifies_before_writing_and_never_extracts_paths(self):
        archive = BytesIO()
        with tarfile.open(fileobj=archive, mode='w:gz') as bundle:
            entry = tarfile.TarInfo('../../openshell')
            entry.size = 6
            bundle.addfile(entry, BytesIO(b'binary'))
        raw = archive.getvalue()
        with tempfile.TemporaryDirectory() as directory:
            destination = Path(directory) / 'bin/openshell'
            with patch.object(INSTALLER, 'urlopen', return_value=BytesIO(raw)):
                with self.assertRaises(ValueError):
                    INSTALLER.install('arm64', destination)
            self.assertFalse(destination.exists())
            with patch.dict(INSTALLER.CHECKSUMS, {'test': ('fixture', hashlib.sha256(raw).hexdigest())}), patch.object(INSTALLER, 'urlopen', return_value=BytesIO(raw)):
                INSTALLER.install('test', destination)
            self.assertEqual(destination.read_bytes(), b'binary')
            self.assertEqual(destination.stat().st_mode & 0o777, 0o755)

    def test_relay_fails_closed_without_starting_a_thread_at_capacity(self):
        relay = object.__new__(TUNNELS.Relay)
        relay.shutdown_request = MagicMock()
        request = object()
        semaphore = MagicMock()
        semaphore.acquire.return_value = False
        with patch.object(TUNNELS, 'CONNECTIONS', semaphore), patch.object(socketserver.ThreadingTCPServer, 'process_request') as spawn:
            relay.process_request(request, ('127.0.0.1', 10))
        semaphore.acquire.assert_called_once_with(blocking=False)
        relay.shutdown_request.assert_called_once_with(request)
        spawn.assert_not_called()
        semaphore.release.assert_not_called()

    def test_relay_releases_capacity_after_handler_and_thread_start_failure(self):
        relay = object.__new__(TUNNELS.Relay)
        semaphore = MagicMock()
        with patch.object(TUNNELS, 'CONNECTIONS', semaphore), patch.object(socketserver.ThreadingTCPServer, 'process_request_thread', side_effect=ValueError):
            with self.assertRaises(ValueError):
                relay.process_request_thread(object(), ('127.0.0.1', 10))
        semaphore.release.assert_called_once()
        semaphore.reset_mock()
        semaphore.acquire.return_value = True
        with patch.object(TUNNELS, 'CONNECTIONS', semaphore), patch.object(socketserver.ThreadingTCPServer, 'process_request', side_effect=RuntimeError):
            with self.assertRaises(RuntimeError):
                relay.process_request(object(), ('127.0.0.1', 10))
        semaphore.release.assert_called_once()

    def test_client_copies_readonly_trust_into_private_disposable_scratch(self):
        with tempfile.TemporaryDirectory() as directory:
            source, target = Path(directory) / 'source', Path(directory) / 'target'
            source.mkdir()
            (source / 'tls.key').write_bytes(b'key-fixture')
            ready = Path(directory) / 'ready'
            paths = {'/run/openshell-cli': source, '/tmp/openshell-cli': target, '/tmp/ioc-openshell-client-ready': ready}
            with patch.object(TUNNELS, 'Path', side_effect=lambda name: paths[name]), patch.object(TUNNELS.time, 'sleep', side_effect=InterruptedError):
                with self.assertRaises(InterruptedError):
                    TUNNELS.client()
            self.assertEqual((target / 'tls.key').read_bytes(), b'key-fixture')
            self.assertEqual(target.stat().st_mode & 0o777, 0o700)
            self.assertEqual((target / 'tls.key').stat().st_mode & 0o777, 0o600)
            self.assertTrue(ready.is_file())
            self.assertEqual((source / 'tls.key').read_bytes(), b'key-fixture')

    def test_client_rejects_trust_symlinks(self):
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory) / 'source'
            source.mkdir()
            (source / 'escape').symlink_to('/etc/passwd')
            with patch.object(TUNNELS, 'Path', side_effect=lambda name: source if name == '/run/openshell-cli' else Path(directory) / 'target'):
                with self.assertRaises(ValueError):
                    TUNNELS.client()


if __name__ == '__main__':
    unittest.main()
