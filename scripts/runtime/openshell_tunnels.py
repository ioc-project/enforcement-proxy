# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Controller-owned native OpenShell ingress tunnels; no authorization logic."""
import hashlib
import json
import os
from pathlib import Path
import select
import shutil
import signal
import socket
import socketserver
import subprocess
import sys
import threading
import time
from urllib.parse import urlsplit

STATUS = Path('/tmp/ioc-openshell-tunnels.json')
CONNECTIONS = threading.BoundedSemaphore(128)
# Native agent turns can be quiet while awaiting several downstream model calls.
IDLE_TIMEOUT_SECONDS = 300


def client():
    source, target = Path('/run/openshell-cli'), Path('/tmp/openshell-cli')
    # The read-only original remains authoritative on the next generation.
    # Last-used/cache writes and copied client keys live only in private tmpfs.
    for path in source.rglob('*'):
        if path.is_symlink():
            raise ValueError('CLI trust input must not contain symlinks')
    shutil.copytree(source, target, dirs_exist_ok=False)
    for path in [target, *target.rglob('*')]:
        path.chmod(0o700 if path.is_dir() else 0o600)
    Path('/tmp/ioc-openshell-client-ready').touch(mode=0o600)
    while True:
        time.sleep(3600)


def initialize_kubernetes_client(receipt_path, source=Path('/run/openshell-cli'),
                                 target=Path('/tmp/openshell-cli')):
    """Copy only projected administrative TLS into private writable tmpfs.

    Kubelet's atomic Secret projection contains symlinks. Resolve each exact
    expected file beneath the mount rather than copying projection internals.
    """
    with Path(receipt_path).open('rb') as stream:
        raw = stream.read(1048577)
    if len(raw) > 1048576:
        raise ValueError('client receipt exceeds limit')
    receipt = json.loads(raw)
    gateway = receipt['gateway']
    endpoint = urlsplit(gateway['endpoint'])
    if (gateway['gateway'] != 'kubernetes' or endpoint.scheme != 'https'
            or not endpoint.hostname or endpoint.username or endpoint.password
            or endpoint.path not in ('', '/') or endpoint.query or endpoint.fragment
            or not isinstance(receipt['sandboxes'], dict)
            or not isinstance(receipt['tunnels'], dict)):
        raise ValueError('invalid Kubernetes administrative receipt')
    relative = Path('openshell/gateways/kubernetes/mtls')
    content = {}
    source = Path(source)
    root = source.resolve(strict=True)
    for filename in ('ca.crt', 'tls.crt', 'tls.key'):
        path = (source / relative / filename).resolve(strict=True)
        if not path.is_relative_to(root) or not path.is_file():
            raise ValueError('CLI trust input escapes projection')
        with path.open('rb') as stream:
            value = stream.read(1048577)
        if not value or len(value) > 1048576:
            raise ValueError('invalid CLI trust file')
        content[filename] = value
    target = Path(target)
    # EmptyDir survives container restarts. Rebuild the private CLI cache from
    # authoritative projected trust, rejecting a replaced path.
    if target.is_symlink():
        raise ValueError('private CLI path must not be a symlink')
    if target.exists():
        if not target.is_dir() or target.stat().st_uid != os.getuid():
            raise ValueError('private CLI path ownership differs')
        shutil.rmtree(target)
    target.mkdir(mode=0o700, exist_ok=False)
    directory = target / relative
    directory.mkdir(parents=True, mode=0o700)
    for filename, value in content.items():
        path = directory / filename
        with path.open('xb') as stream:
            stream.write(value)
        path.chmod(0o600)
    metadata = {'name': 'kubernetes', 'gateway_endpoint': gateway['endpoint'],
                'is_remote': False, 'gateway_port': endpoint.port or 443,
                'auth_mode': 'mtls'}
    (directory.parent / 'metadata.json').write_text(json.dumps(metadata))
    for path in [target, *target.rglob('*')]:
        path.chmod(0o700 if path.is_dir() else 0o600)


class Relay(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True

    def process_request(self, request, client_address):
        if not CONNECTIONS.acquire(blocking=False):
            self.shutdown_request(request)
            return
        try:
            super().process_request(request, client_address)
        except BaseException:
            CONNECTIONS.release()
            raise

    def process_request_thread(self, request, client_address):
        try:
            super().process_request_thread(request, client_address)
        finally:
            CONNECTIONS.release()


class Connection(socketserver.BaseRequestHandler):
    def handle(self):
        server = self.server
        with server.selection_lock:
            target = server.targets[server.next_target % len(server.targets)]
            server.next_target += 1
        try:
            with socket.create_connection(('127.0.0.1', target), timeout=3) as upstream:
                self.request.setblocking(False)
                upstream.setblocking(False)
                peers = {self.request: upstream, upstream: self.request}
                while peers:
                    ready, _, _ = select.select(list(peers), [], [], IDLE_TIMEOUT_SECONDS)
                    if not ready:
                        return
                    for source in ready:
                        data = source.recv(65536)
                        if not data:
                            # EOF ends only this direction; the peer may still reply.
                            peers.pop(source).shutdown(socket.SHUT_WR)
                            continue
                        destination = peers[source]
                        view = memoryview(data)
                        deadline = time.monotonic() + 3
                        while view:
                            remaining = deadline - time.monotonic()
                            if remaining <= 0:
                                return
                            _, writable, _ = select.select([], [destination], [], remaining)
                            if not writable:
                                return
                            sent = destination.send(view)
                            if sent == 0:
                                return
                            view = view[sent:]
        except (OSError, ValueError):
            return


def run(path, administrative=False):
    raw = Path(path).read_bytes()
    receipt = json.loads(raw)
    gateway = receipt['gateway']
    children, servers = [], []
    def stop(*_):
        for child in children:
            child.terminate()
        for server in servers:
            server.server_close()
        STATUS.unlink(missing_ok=True)
        raise SystemExit(1)
    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    try:
        slot = 0
        # Retirement must keep the CLI alive after the forwarded sandbox exits.
        for key in sorted(receipt['tunnels']) if not administrative else []:
            tunnel = receipt['tunnels'][key]
            backends = []
            for sandbox_key in sorted(receipt['sandboxes']):
                sandbox = receipt['sandboxes'][sandbox_key]
                if sandbox['service'] != tunnel['Service']:
                    continue
                port = 30000 + slot
                slot += 1
                if port > 65535:
                    raise ValueError('tunnel capacity exceeded')
                args = ['openshell', '--gateway', gateway['gateway'], '--gateway-endpoint', gateway['endpoint'],
                        '--workspace', 'default', '--color', 'never', 'forward', 'service', sandbox['name'],
                        '--target-port', str(tunnel['TargetPort']), '--local', f'127.0.0.1:{port}']
                children.append(subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL))
                backends.append(port)
            if not backends:
                raise ValueError('tunnel has no bound sandbox')
            server = Relay(('0.0.0.0', tunnel['LocalPort']), Connection)
            server.targets, server.next_target, server.selection_lock = backends, 0, threading.Lock()
            servers.append(server)
            threading.Thread(target=server.serve_forever, daemon=True).start()
        # Qualify all local forward listeners before exposing a healthy receipt.
        deadline = time.monotonic() + 20
        for server in servers:
            for port in server.targets:
                while True:
                    if any(child.poll() is not None for child in children):
                        raise ValueError('OpenShell service forward exited')
                    try:
                        with socket.create_connection(('127.0.0.1', port), timeout=.2):
                            break
                    except OSError:
                        if time.monotonic() >= deadline:
                            raise ValueError('OpenShell service forward not ready') from None
                        time.sleep(.1)
        status = {'pid': os.getpid(), 'children': [child.pid for child in children], 'sha256': hashlib.sha256(raw).hexdigest()}
        STATUS.write_text(json.dumps(status))
        STATUS.chmod(0o600)
        while all(child.poll() is None for child in children):
            time.sleep(.25)
    finally:
        stop()


def healthcheck(path):
    status = json.loads(STATUS.read_text())
    if status['sha256'] != hashlib.sha256(Path(path).read_bytes()).hexdigest():
        raise ValueError('tunnel receipt changed')
    for pid in [status['pid'], *status['children']]:
        # The Kubernetes client itself is PID 1; reject process-group IDs and bools.
        if type(pid) is not int or pid < 1:
            raise ValueError('invalid tunnel process')
        os.kill(pid, 0)


if __name__ == '__main__':
    try:
        if sys.argv[1] == '--client':
            client()
        elif sys.argv[1] in ('--kubernetes-client', '--kubernetes-admin'):
            STATUS.unlink(missing_ok=True)
            Path('/tmp/ioc-openshell-client-ready').unlink(missing_ok=True)
            initialize_kubernetes_client(sys.argv[2])
            Path('/tmp/ioc-openshell-client-ready').touch(mode=0o600)
            run(sys.argv[2], administrative=sys.argv[1] == '--kubernetes-admin')
        elif sys.argv[1] == '--client-healthcheck':
            deadline = time.monotonic() + 5
            while not Path('/tmp/ioc-openshell-client-ready').is_file():
                if time.monotonic() >= deadline:
                    raise ValueError('client trust not initialized')
                time.sleep(.05)
        elif sys.argv[1] == '--healthcheck':
            healthcheck(sys.argv[2])
        else:
            run(sys.argv[1])
    except (OSError, ValueError, KeyError, IndexError, TypeError):
        raise SystemExit(1) from None
