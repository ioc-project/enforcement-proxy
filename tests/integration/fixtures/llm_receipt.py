#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Qualification-only real-provider forwarder with an independent receiver receipt.

AI_GATEWAY_BASE_URL must be HTTPS; AI_GATEWAY_API_KEY stays in this process.
Model traffic enters 0.0.0.0:19444/v1/*; receipts use 127.0.0.1:19445/.
Set LLM_FIXTURE_RECEIPT_HOST=0.0.0.0 only when publishing that port on host
loopback explicitly. This is not a policy engine or a normal demo dependency.
"""
from dataclasses import dataclass, field
import http.client
from http.server import BaseHTTPRequestHandler, HTTPServer, ThreadingHTTPServer
import json
import math
import os
import ssl
import threading
from urllib.parse import urlsplit
import uuid

MAX_BODY = 4 << 20
MAX_CONCURRENCY = 32
HOP_HEADERS = {'connection', 'keep-alive', 'proxy-authenticate', 'proxy-authorization',
               'proxy-connection', 'te', 'trailer', 'transfer-encoding', 'upgrade'}


@dataclass(frozen=True)
class Config:
    host: str
    port: int
    prefix: str
    api_key: str = field(repr=False)
    connect_timeout: float = 5
    read_timeout: float = 60

    @classmethod
    def from_env(cls, env):
        try:
            base, key = env['AI_GATEWAY_BASE_URL'], env['AI_GATEWAY_API_KEY']
            target = urlsplit(base)
            if (target.scheme != 'https' or not target.hostname or target.username is not None
                    or target.password is not None or target.query or target.fragment
                    or '\\' in base or any(c.isspace() or ord(c) < 32 for c in base)
                    or not key or not key.isascii() or any(c.isspace() or ord(c) < 33 or ord(c) == 127 for c in key)):
                raise ValueError
            port = target.port if target.port is not None else 443
            connect = float(env.get('LLM_FIXTURE_CONNECT_TIMEOUT', '5'))
            read = float(env.get('LLM_FIXTURE_READ_TIMEOUT', '60'))
            if not 1 <= port <= 65535 or any(not math.isfinite(t) or not 0 < t <= 300 for t in (connect, read)):
                raise ValueError
            return cls(target.hostname, port, target.path.rstrip('/'), key, connect, read)
        except (KeyError, ValueError, TypeError):
            raise ValueError('invalid LLM receipt fixture configuration') from None


def end_to_end(headers):
    blocked = HOP_HEADERS | {'content-length'}
    for name, value in headers:
        if name.lower() == 'connection':
            blocked |= {item.strip().lower() for item in value.split(',')}
    return [(name, value) for name, value in headers if name.lower() not in blocked]


class BoundedServer(ThreadingHTTPServer):
    daemon_threads = True
    request_queue_size = MAX_CONCURRENCY

    def __init__(self, address, handler):
        self.slots = threading.BoundedSemaphore(MAX_CONCURRENCY)
        self.stopping = threading.Event()
        super().__init__(address, handler)

    def process_request(self, request, address):
        # Backpressure before spawning a thread, not an unbounded set of waiters.
        while not self.stopping.is_set():
            if self.slots.acquire(timeout=0.1):
                break
        else:
            self.shutdown_request(request)
            return
        try:
            super().process_request(request, address)
        except BaseException:
            self.slots.release()
            raise

    def process_request_thread(self, request, address):
        try:
            super().process_request_thread(request, address)
        finally:
            self.slots.release()

    def handle_error(self, request, address):
        pass  # Never print exception text containing request or credential data.


class QuietHandler(BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'

    def setup(self):
        super().setup()
        self.connection.settimeout(10)

    def log_message(self, *args):
        pass

    def reply(self, status, payload):
        body = json.dumps(payload, separators=(',', ':')).encode()
        self.close_connection = True
        self.send_response_only(status)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.send_header('Connection', 'close')
        self.end_headers()
        if self.command != 'HEAD':
            self.wfile.write(body)


class ModelHandler(QuietHandler):
    def forward(self):
        self.close_connection = True
        if not self.path.startswith('/v1/') or '#' in self.path:
            return self.reply(404, {'error': 'not_found'})
        fixture = self.server.fixture
        with fixture.lock:
            fixture.count += 1
        lengths = self.headers.get_all('Content-Length', [])
        if self.headers.get('Transfer-Encoding') is not None or len(lengths) > 1:
            return self.reply(400, {'error': 'invalid_request_framing'})
        length = lengths[0] if lengths else '0'
        if not length.isascii() or not length.isdecimal():
            return self.reply(400, {'error': 'invalid_content_length'})
        if len(length) > 10 or int(length) > MAX_BODY:
            return self.reply(413, {'error': 'request_too_large'})
        if not lengths and self.command in ('POST', 'PUT', 'PATCH'):
            return self.reply(411, {'error': 'content_length_required'})
        connection, committed = None, False
        try:
            body = self.rfile.read(int(length))
            if len(body) != int(length):
                return self.reply(400, {'error': 'incomplete_request_body'})
            config = fixture.config
            headers = {name: value for name, value in end_to_end(self.headers.items())
                       if name.lower() not in ('host', 'authorization', 'expect')}
            headers.update(Authorization='Bearer ' + config.api_key,
                           **{'Content-Length': str(len(body)), 'Connection': 'close'})
            connection = fixture.connection_factory(config.host, config.port,
                timeout=config.connect_timeout, context=fixture.tls_context)
            connection.connect()
            connection.sock.settimeout(config.read_timeout)
            connection.request(self.command, config.prefix + self.path[len('/v1'):], body, headers)
            response = connection.getresponse()
            self.send_response_only(response.status)
            for name, value in end_to_end(response.getheaders()):
                self.send_header(name, value)
            # HTTPResponse removes chunk framing; downstream is close-delimited.
            self.send_header('Connection', 'close')
            committed = True
            self.end_headers()
            if self.command != 'HEAD':
                while chunk := response.read1(64 << 10):
                    self.wfile.write(chunk)
                    self.wfile.flush()
        except (OSError, http.client.HTTPException, UnicodeError) as error:
            if not committed:
                self.reply(504 if isinstance(error, TimeoutError) else 502, {'error': 'upstream_unavailable'})
        finally:
            if connection is not None:
                connection.close()

    do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = do_HEAD = do_OPTIONS = forward


class ReceiptHandler(QuietHandler):
    def do_GET(self):
        if self.path != '/':
            return self.reply(404, {'error': 'not_found'})
        fixture = self.server.fixture
        with fixture.lock:
            snapshot = {'instance_id': fixture.instance_id, 'count': fixture.count}
        self.reply(200, snapshot)


class Fixture:
    def __init__(self, config, model_address=('0.0.0.0', 19444), receipt_address=('127.0.0.1', 19445)):
        self.config = config
        self.instance_id, self.count = str(uuid.uuid4()), 0
        self.lock = threading.Lock()
        self.tls_context = ssl.create_default_context()
        self.connection_factory = http.client.HTTPSConnection
        self.model = BoundedServer(model_address, ModelHandler)
        try:
            self.receipts = HTTPServer(receipt_address, ReceiptHandler)
        except BaseException:
            self.model.server_close()
            raise
        self.model.fixture = self.receipts.fixture = self
        self.threads = []

    def __enter__(self):
        for server in (self.model, self.receipts):
            thread = threading.Thread(target=server.serve_forever, kwargs={'poll_interval': 0.05}, daemon=True)
            thread.start()
            self.threads.append(thread)
        return self

    def __exit__(self, *args):
        self.model.stopping.set()
        for server in (self.model, self.receipts):
            server.shutdown()
            server.server_close()
        for thread in self.threads:
            thread.join()


def main():
    try:
        config = Config.from_env(os.environ)
        with Fixture(config, (os.getenv('LLM_FIXTURE_MODEL_HOST', '0.0.0.0'), 19444),
                     (os.getenv('LLM_FIXTURE_RECEIPT_HOST', '127.0.0.1'), 19445)) as fixture:
            print('LLM qualification receiver ready: model=19444 receipt=19445', flush=True)
            fixture.threads[0].join()
    except KeyboardInterrupt:
        pass
    except (OSError, ValueError):
        raise SystemExit('LLM receipt fixture startup failed; check configuration and listener addresses') from None


if __name__ == '__main__':
    main()
