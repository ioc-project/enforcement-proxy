# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Real TCP regressions for the OpenShell ingress tunnel, without a live gateway."""
from contextlib import contextmanager
import importlib.util
from pathlib import Path
import socket
import socketserver
import threading
import unittest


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
