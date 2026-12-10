#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Prove zero downstream bytes while actual Envoy awaits a response disposition.

Uses a controlled CF/Collector/upstream, not live CFN/SCOPE. The upstream sends
headers and its complete JSON before the response RPC enters an explicit barrier.
The client observes the raw socket before that barrier is released. This catches
both header/body leakage and informational responses; request latency is irrelevant.
"""
import argparse
from datetime import datetime, timedelta, timezone
import http.client
import io
import json
from pathlib import Path
import select
import shutil
import socket
import subprocess
import tempfile
import time
from urllib.parse import urlsplit
from urllib.request import urlopen
import uuid

from activation import ActivationLease

ROOT = Path(__file__).resolve().parents[2]


class PrematureResponse(AssertionError):
    """The downstream socket contained bytes while the decision was pending."""


class BarrierLease(ActivationLease):
    """Bounded static fixture lease; avoids Docker Desktop host-rename races.

    Controller renewal/revocation is covered separately. This campaign needs a
    stable admitted request so that only the response decision is under test.
    """
    def _write(self, revoked=False):
        super()._write(revoked)
        if not revoked:
            state = json.loads(self.path.read_text())
            state['expires_at'] = (datetime.now(timezone.utc) + timedelta(seconds=60)).isoformat()
            self.path.write_text(json.dumps(state))

    def _renew(self):
        self.stopped.wait()


def docker(*args, check=True):
    result = subprocess.run(['docker', *args], text=True, capture_output=True, check=check)
    return result.stdout.strip()


def control(base, path):
    with urlopen(base + path, timeout=2) as response:
        body = response.read()
        return json.loads(body) if body else None


def assert_silent(sock, seconds=0):
    if select.select([sock], [], [], seconds)[0]:
        data = sock.recv(65536)
        error = {'message': 'downstream became readable before response decision',
                 'bytes_before_decision': len(data), 'wire': data.decode(errors='replace')}
        if data:
            raise PrematureResponse(error)
        raise AssertionError(error)


def check_informational_control(base):
    """Verify that the same socket assertion detects the fixture's native HTTP 103."""
    endpoint = urlsplit(base)
    with socket.create_connection((endpoint.hostname, endpoint.port), timeout=3) as sock:
        sock.sendall(b'GET /early HTTP/1.1\r\nHost: fixture\r\nConnection: close\r\n\r\n')
        try:
            assert_silent(sock, 3)
        except PrematureResponse as error:
            prefix = b'HTTP/1.1 103 '
            wire = error.args[0]['wire'].encode()
            if len(wire) < len(prefix):
                with sock.makefile('rb') as remaining:
                    wire += remaining.read(len(prefix) - len(wire))
            assert wire.startswith(prefix), wire
            return 103
        raise AssertionError('socket detector missed the informational control')


def pending(address, base, action, path):
    trace = uuid.uuid4().hex
    protocol = 'mcp' if path.startswith('mcp-') else 'a2a'
    control(base, '/arm?trace=' + trace + '&action=' + action + '&protocol=' + protocol)
    sock = socket.create_connection(address, timeout=6)
    try:
        traceparent = '00-' + trace + '-1111111111111111-01'
        if protocol == 'mcp':
            body = json.dumps({'jsonrpc': '2.0', 'id': trace, 'method': 'tools/call',
                               'params': {'name': 'fixture', '_meta': {'traceparent': traceparent,
                                          'session.id': 'fixture-' + trace, 'event.id': 'sent-' + trace}}})
        else:
            body = json.dumps({'message': {'messageId': trace, 'metadata': {'observe': {
                'traceparent': traceparent, 'session_id': 'fixture-' + trace, 'event.id': 'sent-' + trace}}}})
        request = ('POST /' + path + ' HTTP/1.1\r\nHost: fixture\r\nContent-Type: application/json\r\n'
                   'Content-Length: ' + str(len(body)) + '\r\nConnection: close\r\n\r\n' + body)
        sock.sendall(request.encode())
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline:
            assert_silent(sock)
            state = control(base, '/state?trace=' + trace)
            if state['ready']:
                assert state['pending'] and not state['released'] and state['response_span'] == state['request_span'], state
                return trace, sock
            time.sleep(.01)
        raise AssertionError('response GetDisposition never entered the barrier')
    except BaseException:
        sock.close()
        raise


class WireSocket:
    def __init__(self, raw):
        self.raw = raw

    def makefile(self, *_args, **_kwargs):
        return io.BytesIO(self.raw)


def finish(trace, sock, base, action, path):
    try:
        # The CF handler is definitely pending here, independently of how long
        # request authorization and upstream processing took.
        assert_silent(sock, .25)
        state = control(base, '/state?trace=' + trace)
        assert state['pending'] and not state['released'], state
        assert_silent(sock)
        if action != 'timeout':
            control(base, '/release?trace=' + trace)
        raw = bytearray()
        while True:
            data = sock.recv(65536)
            if not data:
                break
            raw.extend(data)
        response = http.client.HTTPResponse(WireSocket(bytes(raw)))
        response.begin()
        body = response.read()
        assert response.status == (200 if action == 'allow' else 403), bytes(raw)
        if action == 'allow':
            if path.startswith('mcp-'):
                assert json.loads(body) == {'jsonrpc': '2.0', 'id': trace,
                    'result': {'content': [{'type': 'text', 'text': 'body-secret'}]}}, bytes(raw)
            else:
                assert body == b'{"result":"body-secret"}', bytes(raw)
            assert response.getheader('X-Upstream-Secret') == 'header-secret', bytes(raw)
            assert response.getheader('X-Early-Secret') is None, bytes(raw)
        else:
            assert all(secret not in raw for secret in (b'body-secret', b'header-secret', b'early-secret')), bytes(raw)
            assert response.getheader('X-Upstream-Secret') is None, bytes(raw)
        deadline = time.monotonic() + 2
        state = control(base, '/state?trace=' + trace)
        while state['pending'] and time.monotonic() < deadline:
            time.sleep(.01)
            state = control(base, '/state?trace=' + trace)
        assert not state['pending'], state
        assert state['canceled'] == (action == 'timeout'), state
        assert state['completed'] == (action != 'timeout'), state
        return {'action': action, 'path': path, 'trace_id': trace, 'bytes_before_decision': 0,
                'status': response.status, 'decision': state, 'wire': bytes(raw).decode(), 'passed': True}
    finally:
        sock.close()


def run_cases(address, base, evidence):
    for action, path in [('allow', 'data'), ('block', 'data'), ('timeout', 'data'),
                         ('allow', 'early'), ('block', 'early'),
                         ('allow', 'mcp-data'), ('block', 'mcp-data'), ('timeout', 'mcp-data'),
                         ('allow', 'mcp-early'), ('block', 'mcp-early')]:
        trace, sock = pending(address, base, action, path)
        case = finish(trace, sock, base, action, path)
        evidence['cases'].append(case)
        print('PASS:', action, path, 'zero bytes before decision', flush=True)
    batch = []
    try:
        for action in ('allow', 'block', 'allow', 'block'):
            batch.append((*pending(address, base, action, 'data'), action))
        for trace, sock, action in batch:
            case = finish(trace, sock, base, action, 'data-concurrent')
            evidence['cases'].append(case)
            print('PASS:', action, 'concurrent', 'zero bytes before decision', flush=True)
    finally:
        for _, sock, _ in batch:
            sock.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--plugin-image', default='ioc-enforcement-sidecar:response-dev')
    parser.add_argument('--envoy-image', required=True, help='Qualified native Envoy image matching the plugin ABI')
    parser.add_argument('--fixture-binary', type=Path, required=True, help='Linux build of backend/tests/fixtures/responsebarrier')
    parser.add_argument('--network', help='Reuse an existing test network; otherwise create an isolated network')
    parser.add_argument('--subnet', help='Explicit subnet for a newly created test network')
    args = parser.parse_args()
    prefix = 'noa-response-barrier-' + uuid.uuid4().hex[:10]
    out = ROOT / 'integration-results/noa' / prefix
    out.mkdir(parents=True)
    evidence = {'passed': False, 'scope': 'real Envoy, controlled CF decision barrier; test-only activation lease',
                'proxy_100_continue': False, 'cases': []}
    containers = []
    network = args.network or prefix
    created_network = False
    try:
        if not args.network:
            docker('network', 'create', *(['--subnet', args.subnet] if args.subnet else []), network)
            created_network = True
        with tempfile.TemporaryDirectory(prefix=prefix) as temporary, BarrierLease(temporary) as lease:
            directory = Path(temporary)
            directory.chmod(0o755)
            shutil.copy2(args.fixture_binary, directory / 'fixture')
            artifact = prefix + '-artifact'
            containers.append(artifact)
            docker('create', '--name', artifact, args.plugin_image)
            docker('cp', artifact + ':/ioc_sidecar_core.so', str(directory / 'plugin.so'))
            upstream = prefix + '-upstream'
            containers.append(upstream)
            docker('run', '-d', '--name', upstream, '--network', network, '--entrypoint', '/config/fixture',
                   '-p', '127.0.0.1::8080', '-v', str(directory) + ':/config:ro', args.envoy_image)
            base = 'http://' + docker('port', upstream, '8080/tcp')
            routes = [{'path': '/' + path, 'mas_id': 'response-test', 'source_agent_id': 'caller',
                       'destination_agent_id': 'worker', 'protocol': 'a2a', 'item_kind': 'l9_message',
                       'operating_model': 'hosted', 'activity_context': 'a2a_observe', 'allow_insecure_local': True,
                       'upstream_cluster': 'fixture'} for path in ('data', 'early')]
            routes.extend({'path': '/' + path, 'mas_id': 'response-test', 'source_agent_id': 'caller',
                           'destination_agent_id': 'mcp-server', 'protocol': 'mcp', 'item_kind': 'tool_call',
                           'operating_model': 'hosted', 'activity_context': 'mcp_observe', 'allow_insecure_local': True,
                           'upstream_cluster': 'fixture', 'jsonrpc_methods': ['tools/call']}
                          for path in ('mcp-data', 'mcp-early'))
            (directory / 'profile.json').write_text(json.dumps({'mediation': {'inbound': {'routes': routes}, 'outbound': {'routes': []}}}))
            plugin = {'name': 'envoy.filters.http.golang', 'typed_config': {
                '@type': 'type.googleapis.com/envoy.extensions.filters.http.golang.v3alpha.Config',
                'library_id': 'ioc-sidecar-core', 'library_path': '/config/plugin.so', 'plugin_name': 'ioc_sidecar_core',
                'plugin_config': {'@type': 'type.googleapis.com/google.protobuf.StringValue',
                                  'value': json.dumps(lease.reference('/config/profile.json') | {'direction': 'inbound'})}}}
            hcm = {'@type': 'type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager',
                   'stat_prefix': 'barrier', 'proxy_100_continue': False,
                   'route_config': {'name': 'local', 'virtual_hosts': [{'name': 'fixture', 'domains': ['*'],
                       'routes': [{'match': {'prefix': '/'}, 'route': {'cluster': 'fixture', 'timeout': '10s'}}]}]},
                   'http_filters': [plugin, {'name': 'envoy.filters.http.router', 'typed_config': {'@type': 'type.googleapis.com/envoy.extensions.filters.http.router.v3.Router'}}]}
            config = {'static_resources': {
                'listeners': [{'name': 'barrier', 'address': {'socket_address': {'address': '0.0.0.0', 'port_value': 18080}},
                               'filter_chains': [{'filters': [{'name': 'envoy.filters.network.http_connection_manager', 'typed_config': hcm}]}]}],
                'clusters': [{'name': 'fixture', 'type': 'STRICT_DNS', 'connect_timeout': '1s', 'load_assignment': {
                    'cluster_name': 'fixture', 'endpoints': [{'lb_endpoints': [{'endpoint': {'address': {'socket_address': {'address': upstream, 'port_value': 8080}}}}]}]}}]}}
            (directory / 'envoy.json').write_text(json.dumps(config))
            environment = {'CF_ENFORCEMENT_ADDRESS': upstream + ':9003', 'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'true',
                           'CF_ENFORCEMENT_TIMEOUT': '3s', 'AUDIT_QUEUE_CAPACITY': '256', 'AUDIT_RPC_TIMEOUT': '2s',
                           'AUDIT_CAPTURE_MAX_BYTES': '4096', 'AUDIT_REDACT_PATTERNS': '[]', 'MAX_MEDIATED_BODY_BYTES': '4096',
                           'A2A_RESPONSE_ENABLED': 'true', 'MCP_RESPONSE_ENABLED': 'true', 'A2A_RESPONSE_HOLD_TIMEOUT': '5s'}
            envoy = prefix + '-envoy'
            containers.append(envoy)
            docker('run', '-d', '--name', envoy, '--network', network, '--entrypoint', '/usr/local/bin/envoy',
                   '-p', '127.0.0.1::18080', '-v', str(directory) + ':/config:ro',
                   *[item for k, v in environment.items() for item in ('-e', k + '=' + v)],
                   args.envoy_image, '-c', '/config/envoy.json', '--concurrency', '1', '--log-level', 'warn')
            host, port = docker('port', envoy, '18080/tcp').split(':')
            address = (host, int(port))
            for _ in range(100):
                try:
                    control(base, '/health')
                    connection = http.client.HTTPConnection(*address, timeout=1)
                    try:
                        connection.request('GET', '/health')
                        response = connection.getresponse()
                        response.read()
                    finally:
                        connection.close()
                    break
                except (OSError, http.client.HTTPException):
                    time.sleep(.1)
            else:
                raise AssertionError('fixture/Envoy did not become ready')
            evidence['direct_fixture_control'] = check_informational_control(base)
            run_cases(address, base, evidence)
            evidence['passed'] = True
    except PrematureResponse as error:
        evidence['error'] = error.args[0]
        raise
    except Exception as error:
        evidence['error'] = str(error)
        raise
    finally:
        for container in reversed(containers):
            if container.endswith('-envoy'):
                logs = subprocess.run(['docker', 'logs', container], text=True, capture_output=True)
                (out / 'envoy.log').write_text(logs.stdout + logs.stderr)
            docker('rm', '-f', container, check=False)
        if created_network:
            docker('network', 'rm', network, check=False)
        (out / 'evidence.json').write_text(json.dumps(evidence, indent=2) + '\n')
        print('Evidence:', out / 'evidence.json', flush=True)


if __name__ == '__main__':
    main()
