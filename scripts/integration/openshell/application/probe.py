# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Count real HTTP receiver effects; generate controlled protocol requests only."""
import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import threading
import time
import uuid
import urllib.error
import urllib.request

COUNTS = {}
LOCK = threading.Lock()
INSTANCE = uuid.uuid4().hex


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        with LOCK:
            body = json.dumps({'instance_id': INSTANCE, 'counts': COUNTS} if self.path == '/counts' else {'ready': True}).encode()
        self.respond(body)

    def do_POST(self):
        data = self.rfile.read(int(self.headers.get('Content-Length', '0')))
        with LOCK:
            COUNTS[self.path] = COUNTS.get(self.path, 0) + 1
        self.respond(json.dumps({'received': json.loads(data), 'traceparent': self.headers.get('traceparent')}).encode())

    def respond(self, body):
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_):
        pass


def call(protocol, trace, span):
    parent = '00-' + trace + '-' + span + '-01'
    if protocol == 'a2a':
        url = json.loads(os.environ['A2A_HTTP_URLS'])['peer'] + '/message:send'
        body = {'message': {'messageId': trace, 'parts': [{'text': 'native integration probe'}],
                            'metadata': {'observe': {'traceparent': parent}}}}
    elif protocol == 'mcp':
        url = os.environ['MCP_SERVER_URL']
        body = {'jsonrpc': '2.0', 'id': trace, 'method': 'tools/call',
                'params': {'name': 'probe', 'arguments': {'message': 'native probe'}, '_meta': {'traceparent': parent}}}
    else:
        url = os.environ['AI_GATEWAY_BASE_URL'] + '/chat/completions'
        body = {'model': 'controlled-http-receiver', 'messages': [{'role': 'user', 'content': 'native integration probe'}]}
    req = urllib.request.Request(url, data=json.dumps(body).encode(),
                                 headers={'Content-Type': 'application/json', 'traceparent': parent})
    try:
        with urllib.request.urlopen(req, timeout=10) as response:
            result = {'status': response.status, 'body': response.read().decode()}
    except urllib.error.HTTPError as error:
        result = {'status': error.code, 'body': error.read().decode()}
    except (OSError, urllib.error.URLError) as error:
        result = {'error': type(error).__name__}
    return {'protocol': protocol, 'trace': trace, 'span': span, 'result': result}


def bypass():
    import socket
    from urllib.parse import urlsplit
    for name in ('HTTP_PROXY', 'HTTPS_PROXY', 'ALL_PROXY', 'http_proxy', 'https_proxy', 'all_proxy'):
        os.environ.pop(name, None)
    assert not any(os.path.exists(p) for p in ('/run/openshell-cli', '/run/openshell-tls/tls.key',
                                               '/etc/ioc/control', '/var/run/docker.sock'))
    target = urlsplit(os.environ['AI_GATEWAY_BASE_URL'])
    statuses = []
    for path in (target.path.rstrip('/') + '/chat/completions', target.path.rstrip('/') + '/not-allowed'):
        with socket.create_connection((target.hostname, target.port), timeout=5) as connection:
            connection.sendall(('POST ' + path + ' HTTP/1.1\r\nHost: ' + target.netloc +
                '\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}').encode('ascii'))
            head = b''
            while b'\r\n\r\n' not in head and len(head) < 8192:
                chunk = connection.recv(1024)
                assert chunk, 'No HTTP verdict on raw TCP request'
                head += chunk
            status = int(head.split(b'\r\n', 1)[0].split()[1])
            assert status == 403, 'Raw TCP or alternate HTTP route escaped mediation'
            statuses.append(status)
    return {'raw_tcp_denied': True, 'direct_status': statuses[0], 'alternate_status': statuses[1]}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('action', choices=('serve', 'health', 'counts', 'call', 'bypass'))
    parser.add_argument('arguments', nargs='*')
    args = parser.parse_args()
    if args.action == 'serve':
        ThreadingHTTPServer(('0.0.0.0', 8080), Handler).serve_forever()
    elif args.action in ('health', 'counts'):
        started = time.monotonic()
        if args.action == 'health':
            # Controlled CI latency exercises the native readiness execution
            # budget without delaying business requests or receiver counters.
            time.sleep(float(os.getenv('IOC_TEST_READINESS_DELAY_SECONDS', '0')))
        with urllib.request.urlopen('http://127.0.0.1:8080/' + ('ready' if args.action == 'health' else 'counts'), timeout=2) as response:
            result = json.load(response)
        if args.action == 'health':
            result['probe_elapsed_seconds'] = time.monotonic() - started
        print(json.dumps(result))
    elif args.action == 'call':
        print(json.dumps(call(*args.arguments)))
    else:
        print(json.dumps(bypass()))


if __name__ == '__main__':
    main()
