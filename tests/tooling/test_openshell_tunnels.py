# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Real TCP regressions for the OpenShell ingress tunnel, without a live gateway."""
from contextlib import contextmanager
import importlib.util
import hashlib
from pathlib import Path
import socket
import socketserver
import threading
import unittest
import json
import tempfile
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location(
    'openshell_tunnels', ROOT / 'scripts/runtime/openshell_tunnels.py')
TUNNELS = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(TUNNELS)


def receive_all(connection):
    chunks = []
    while chunk := connection.recv(65536):
        chunks.append(chunk)
    return b''.join(chunks)


@contextmanager
def running(server):
    thread = threading.Thread(target=server.serve_forever, kwargs={'poll_interval': .01})
    thread.start()
    try:
        yield server.server_address
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)


class OpenShellTunnelTests(unittest.TestCase):
    def test_administrative_mode_stays_healthy_without_forwarding(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt, status = Path(directory) / 'receipt', Path(directory) / 'status'
            receipt.write_text(json.dumps({'gateway': {}, 'tunnels': {'retired': {}}, 'sandboxes': {}}))
            def check_running(_):
                self.assertEqual(json.loads(status.read_text())['children'], [])
                TUNNELS.healthcheck(receipt)
                raise InterruptedError
            with patch.object(TUNNELS, 'STATUS', status), patch.object(TUNNELS.signal, 'signal'), \
                    patch.object(TUNNELS.subprocess, 'Popen') as spawn, \
                    patch.object(TUNNELS, 'Relay') as relay, \
                    patch.object(TUNNELS.time, 'sleep', side_effect=check_running):
                with self.assertRaises(SystemExit):
                    TUNNELS.run(receipt, administrative=True)
                spawn.assert_not_called()
                relay.assert_not_called()
                self.assertFalse(status.exists())

    def test_healthcheck_accepts_pid_one_and_checks_children(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt, status = Path(directory) / 'receipt', Path(directory) / 'status'
            receipt.write_bytes(b'{}')
            state = {'pid': 1, 'children': [42], 'sha256': hashlib.sha256(b'{}').hexdigest()}
            status.write_text(json.dumps(state))
            with patch.object(TUNNELS, 'STATUS', status), patch.object(TUNNELS.os, 'kill') as kill:
                TUNNELS.healthcheck(receipt)
                self.assertEqual(kill.call_args_list, [unittest.mock.call(1, 0), unittest.mock.call(42, 0)])
                kill.side_effect = ProcessLookupError
                with self.assertRaises(ProcessLookupError):
                    TUNNELS.healthcheck(receipt)

    def test_healthcheck_rejects_invalid_process_ids_and_changed_receipt(self):
        with tempfile.TemporaryDirectory() as directory:
            receipt, status = Path(directory) / 'receipt', Path(directory) / 'status'
            receipt.write_bytes(b'{}')
            with patch.object(TUNNELS, 'STATUS', status), patch.object(TUNNELS.os, 'kill'):
                for invalid in (0, -1, True, '1', None):
                    for parent, children in ((invalid, []), (1, [invalid])):
                        with self.subTest(parent=parent, children=children):
                            status.write_text(json.dumps({'pid': parent, 'children': children, 'sha256': hashlib.sha256(b'{}').hexdigest()}))
                            with self.assertRaises(ValueError):
                                TUNNELS.healthcheck(receipt)
                status.write_text(json.dumps({'pid': 1, 'children': [], 'sha256': 'old'}))
                with self.assertRaisesRegex(ValueError, 'receipt changed'):
                    TUNNELS.healthcheck(receipt)

    def test_kubernetes_projected_trust_initializes_private_cli_and_empty_receipt(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source, target = root / 'projection', root / 'private'
            keys = source / '..2026/openshell/gateways/kubernetes/mtls'
            keys.mkdir(parents=True)
            for filename in ('ca.crt', 'tls.crt', 'tls.key'):
                (keys / filename).write_text(filename)
            (source / '..data').symlink_to('..2026')
            (source / 'openshell').symlink_to('..data/openshell')
            receipt = root / 'receipt.json'
            receipt.write_text(json.dumps({'gateway': {'gateway': 'kubernetes', 'endpoint': 'https://binding-gateway.team.svc:8080'}, 'sandboxes': {}, 'tunnels': {}}))
            TUNNELS.initialize_kubernetes_client(receipt, source, target)
            mtls = target / 'openshell/gateways/kubernetes/mtls'
            self.assertEqual((mtls / 'tls.key').read_text(), 'tls.key')
            self.assertEqual((mtls / 'tls.key').stat().st_mode & 0o777, 0o600)
            self.assertFalse((mtls / 'tls.key').is_symlink())
            metadata = json.loads((mtls.parent / 'metadata.json').read_text())
            self.assertEqual(metadata['name'], 'kubernetes')
            self.assertEqual(metadata['gateway_endpoint'], 'https://binding-gateway.team.svc:8080')
            (mtls.parent / 'stale-cache').write_text('old process')
            TUNNELS.initialize_kubernetes_client(receipt, source, target)
            self.assertFalse((mtls.parent / 'stale-cache').exists())
            self.assertEqual((mtls / 'tls.key').read_text(), 'tls.key')

    def test_kubernetes_trust_projection_cannot_escape_source(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = root / 'projection'
            source.mkdir()
            outside = root / 'gateways/kubernetes/mtls'
            outside.mkdir(parents=True)
            (outside / 'ca.crt').write_text('foreign trust')
            (source / 'openshell').symlink_to(root)
            receipt = root / 'receipt.json'
            receipt.write_text(json.dumps({'gateway': {'gateway': 'kubernetes', 'endpoint': 'https://gateway:8080'}, 'sandboxes': {}, 'tunnels': {}}))
            with self.assertRaises(ValueError):
                TUNNELS.initialize_kubernetes_client(receipt, source, root / 'private')

    @contextmanager
    def tunnel(self, handler):
        with running(socketserver.TCPServer(('127.0.0.1', 0), handler)) as target:
            relay = TUNNELS.Relay(('127.0.0.1', 0), TUNNELS.Connection)
            relay.targets = [target[1]]
            relay.next_target = 0
            relay.selection_lock = threading.Lock()
            # Wait for bounded test connections to finish on cleanup.
            relay.daemon_threads = False
            with running(relay) as address:
                yield address

    def test_client_half_close_drains_complete_http_response(self):
        body = b'response chunk\n' * 20000
        response = (f'HTTP/1.1 200 OK\r\nContent-Length: {len(body)}\r\n'
                    'Connection: close\r\n\r\n').encode() + body
        request = b'GET / HTTP/1.1\r\nHost: test\r\n\r\n'
        received = []

        class Upstream(socketserver.BaseRequestHandler):
            def handle(self):
                self.request.settimeout(5)
                received.append(receive_all(self.request))
                self.request.sendall(response)

        # The upstream waits for EOF, so this also proves FIN is forwarded.
        with self.tunnel(Upstream) as address, socket.create_connection(address, timeout=5) as client:
            client.sendall(request)
            client.shutdown(socket.SHUT_WR)
            self.assertEqual(receive_all(client), response)
        self.assertEqual(received, [request])

    def test_upstream_half_close_keeps_client_to_upstream_direction_open(self):
        received = []
        request = b'client data after upstream EOF\n' * 10000

        class Upstream(socketserver.BaseRequestHandler):
            def handle(self):
                self.request.settimeout(5)
                self.request.sendall(b'upstream done sending')
                self.request.shutdown(socket.SHUT_WR)
                received.append(receive_all(self.request))

        with self.tunnel(Upstream) as address, socket.create_connection(address, timeout=5) as client:
            self.assertEqual(receive_all(client), b'upstream done sending')
            client.sendall(request)
            client.shutdown(socket.SHUT_WR)
        self.assertEqual(received, [request])


if __name__ == '__main__':
    unittest.main()
