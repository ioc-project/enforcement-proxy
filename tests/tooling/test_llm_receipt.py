# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Loopback receipt/forwarding tests; no containers, provider calls or SDKs."""
from concurrent.futures import ThreadPoolExecutor
import http.client
import importlib.util
from io import BytesIO, StringIO
import json
from pathlib import Path
import socket
import ssl
import threading
import unittest
from unittest.mock import Mock, patch
import uuid

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('llm_receipt', ROOT / 'tests/integration/fixtures/llm_receipt.py')
receiver = importlib.util.module_from_spec(spec)
spec.loader.exec_module(receiver)


class Response:
    def __init__(self, status=200, chunks=(b'{"ok":true}',), headers=()):
        self.status, self.chunks, self.headers = status, iter(chunks), headers

    def getheaders(self):
        return self.headers

    def read1(self, _):
        return next(self.chunks, b'')


class LLMReceiptTest(unittest.TestCase):
    def setUp(self):
        self.config = receiver.Config.from_env({'AI_GATEWAY_BASE_URL': 'https://provider.example/openai/v1/',
                                                'AI_GATEWAY_API_KEY': 'operator-secret'})
        self.fixture = receiver.Fixture(self.config, ('127.0.0.1', 0), ('127.0.0.1', 0))
        self.connection = Mock()
        self.connection.getresponse.return_value = Response()
        self.fixture.connection_factory = Mock(return_value=self.connection)
        self.fixture.__enter__()
        self.addCleanup(self.fixture.__exit__)

    def request(self, path='/v1/chat/completions', body=b'{}', headers=None, method='POST', receipt=False):
        server = self.fixture.receipts if receipt else self.fixture.model
        client = http.client.HTTPConnection(*server.server_address, timeout=3)
        try:
            client.request(method, path, body, headers or {})
            response = client.getresponse()
            return response.status, response.read(), response.getheaders()
        finally:
            client.close()

    def snapshot(self):
        status, raw, _ = self.request('/', method='GET', receipt=True)
        self.assertEqual(status, 200)
        return json.loads(raw)

    def test_count_before_forward_and_preserve_suffix_body_and_verified_tls(self):
        before = self.snapshot()
        uuid.UUID(before['instance_id'])
        self.assertEqual(before['count'], 0)
        self.connection.request.side_effect = lambda *args: self.assertEqual(self.snapshot()['count'], 1)
        body = b'{"messages":[{"content":"plaintext-secret"}]}'
        status, raw, _ = self.request('/v1/chat/completions?api-version=1', body,
            {'Authorization': 'Bearer caller-secret', 'Connection': 'X-Hop', 'X-Hop': 'remove',
             'Content-Type': 'application/json', 'traceparent': 'native-reference'})
        self.assertEqual((status, raw), (200, b'{"ok":true}'))
        method, target, forwarded, headers = self.connection.request.call_args.args
        self.assertEqual((method, target, forwarded), ('POST', '/openai/v1/chat/completions?api-version=1', body))
        self.assertEqual(headers['Authorization'], 'Bearer operator-secret')
        self.assertEqual(headers['traceparent'], 'native-reference')
        self.assertNotIn('X-Hop', headers)
        self.assertNotIn('Host', headers)
        self.fixture.connection_factory.assert_called_once()
        options = self.fixture.connection_factory.call_args.kwargs
        self.assertEqual(options['timeout'], 5)
        self.assertTrue(options['context'].check_hostname)
        self.assertEqual(options['context'].verify_mode, ssl.CERT_REQUIRED)
        self.connection.sock.settimeout.assert_called_once_with(60)
        self.assertEqual(self.snapshot(), {'instance_id': before['instance_id'], 'count': 1})
        self.assertNotEqual(self.fixture.model.server_address, self.fixture.receipts.server_address)

    def test_provider_http_failure_counts_once_and_is_not_retried(self):
        self.connection.getresponse.return_value = Response(503, (b'provider failure',))
        self.assertEqual(self.request()[:2], (503, b'provider failure'))
        self.assertEqual(self.snapshot()['count'], 1)
        self.connection.request.assert_called_once()
        self.connection.close.assert_called_once()

    def test_connect_failure_timeout_and_certificate_failure_count_without_retry_or_secret_logs(self):
        for error, expected in ((OSError('operator-secret'), 502), (TimeoutError('plaintext-secret'), 504),
                                (ssl.SSLCertVerificationError('operator-secret'), 502)):
            with self.subTest(error=type(error).__name__):
                self.connection.reset_mock()
                self.connection.connect.side_effect = error
                self.fixture.connection_factory.reset_mock()
                before = self.snapshot()['count']
                with patch('sys.stderr', new_callable=StringIO) as stderr:
                    status, raw, _ = self.request(body=b'plaintext-secret')
                self.assertEqual(status, expected)
                self.assertEqual(self.snapshot()['count'], before + 1)
                self.fixture.connection_factory.assert_called_once()
                self.connection.request.assert_not_called()
                self.assertNotIn('secret', raw.decode() + stderr.getvalue())

    def test_sse_stream_is_flushed_before_eof_and_hop_headers_are_removed(self):
        first, release = threading.Event(), threading.Event()
        def chunks():
            yield b'data: {"part":1}\n\n'
            first.set()
            if not release.wait(3):
                raise TimeoutError
            yield b'data: [DONE]\n\n'
        self.connection.getresponse.return_value = Response(200, chunks(),
            (('Content-Type', 'text/event-stream'), ('Transfer-Encoding', 'chunked'),
             ('Content-Length', '999'), ('Connection', 'X-Hop'), ('X-Hop', 'remove'),
             ('Content-Encoding', 'identity')))
        client = http.client.HTTPConnection(*self.fixture.model.server_address, timeout=3)
        try:
            client.request('POST', '/v1/chat/completions', b'{}')
            response = client.getresponse()
            self.assertTrue(first.wait(3))
            self.assertEqual(response.readline(), b'data: {"part":1}\n')
            headers = {name.lower(): value for name, value in response.getheaders()}
            self.assertEqual(headers['connection'], 'close')
            self.assertEqual(headers['content-type'], 'text/event-stream')
            for name in ('transfer-encoding', 'content-length', 'x-hop'):
                self.assertNotIn(name, headers)
            release.set()
            self.assertEqual(response.read(), b'\ndata: [DONE]\n\n')
        finally:
            release.set()
            client.close()

    def test_body_limit_and_unsupported_framing_count_without_forwarding(self):
        for framing, status in ((f'Content-Length: {receiver.MAX_BODY + 1}', 413),
                                ('Content-Length: 1\r\nContent-Length: 1', 400),
                                ('Content-Length: -1', 400), ('Transfer-Encoding: chunked', 400)):
            with self.subTest(framing=framing):
                with socket.create_connection(self.fixture.model.server_address, timeout=3) as client:
                    client.sendall(f'POST /v1/chat/completions HTTP/1.1\r\nHost: local\r\n{framing}\r\n\r\n'.encode())
                    response = http.client.HTTPResponse(client)
                    response.begin()
                    self.assertEqual(response.status, status)
                    response.read()
        self.assertEqual(self.snapshot()['count'], 4)
        self.fixture.connection_factory.assert_not_called()
        self.assertEqual(self.request(body=b'x' * receiver.MAX_BODY)[0], 200)
        self.assertEqual(self.snapshot()['count'], 5)

    def test_real_http_chunk_decoder_forwards_payload_not_upstream_framing(self):
        wire = (b'HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n'
                b'Transfer-Encoding: chunked\r\nTrailer: X-End\r\n\r\n'
                b'6\r\ndata: \r\n6\r\nhi\n\n!?\r\n0\r\nX-End: done\r\n\r\n')
        response = http.client.HTTPResponse(Mock(makefile=Mock(return_value=BytesIO(wire))))
        response.begin()
        self.connection.getresponse.return_value = response
        status, body, headers = self.request()
        self.assertEqual((status, body), (200, b'data: hi\n\n!?'))
        self.assertFalse({'transfer-encoding', 'trailer', 'content-length'} & {name.lower() for name, _ in headers})

    def test_interrupted_stream_is_not_retried_or_replaced_with_an_error_body(self):
        response = Mock(status=200)
        response.getheaders.return_value = [('Content-Type', 'text/event-stream')]
        response.read1.side_effect = [b'data: partial\n\n', OSError('operator-secret')]
        self.connection.getresponse.return_value = response
        with patch('sys.stderr', new_callable=StringIO) as stderr:
            self.assertEqual(self.request()[:2], (200, b'data: partial\n\n'))
        self.assertEqual(stderr.getvalue(), '')
        self.assertEqual(self.snapshot()['count'], 1)
        self.connection.request.assert_called_once()

    def test_redirect_is_returned_without_following_and_receipts_are_not_model_traffic(self):
        self.connection.getresponse.return_value = Response(307, (), (('Location', 'https://elsewhere.example/'),))
        self.assertEqual(self.request()[0], 307)
        self.fixture.connection_factory.assert_called_once()
        self.assertEqual(self.request('/', method='GET')[0], 404)
        self.assertEqual(self.request('/v1/chat/completions', method='GET', receipt=True)[0], 404)
        self.assertEqual(self.snapshot()['count'], 1)

    def test_forwarding_threads_are_bounded_and_receipts_stay_available(self):
        entered, release = threading.Event(), threading.Event()
        lock = threading.Lock()
        active = peak = 0
        def connection(*args, **kwargs):
            client = Mock()
            def connect():
                nonlocal active, peak
                with lock:
                    active += 1
                    peak = max(peak, active)
                    if active == receiver.MAX_CONCURRENCY:
                        entered.set()
                if not release.wait(5):
                    raise TimeoutError
            def close():
                nonlocal active
                with lock:
                    active -= 1
            client.connect.side_effect = connect
            client.close.side_effect = close
            client.getresponse.side_effect = lambda: Response()
            return client
        self.fixture.connection_factory = connection
        with ThreadPoolExecutor(max_workers=receiver.MAX_CONCURRENCY + 1) as pool:
            futures = [pool.submit(self.request) for _ in range(receiver.MAX_CONCURRENCY)]
            try:
                self.assertTrue(entered.wait(3))
                extra = pool.submit(self.request)
                self.assertEqual(self.snapshot()['count'], receiver.MAX_CONCURRENCY)
                self.assertEqual(peak, receiver.MAX_CONCURRENCY)
            finally:
                release.set()
            self.assertTrue(all(future.result()[0] == 200 for future in futures + [extra]))
        self.assertEqual(peak, receiver.MAX_CONCURRENCY)
        self.assertEqual(self.snapshot()['count'], receiver.MAX_CONCURRENCY + 1)


class LLMReceiptConfigTest(unittest.TestCase):
    def test_malformed_config_fails_without_disclosing_values(self):
        valid = {'AI_GATEWAY_BASE_URL': 'https://provider.example/v1', 'AI_GATEWAY_API_KEY': 'operator-secret'}
        invalid = ({}, {'AI_GATEWAY_API_KEY': ''}, {'AI_GATEWAY_API_KEY': 'operator-secret\r\nheader'},
                   {'AI_GATEWAY_BASE_URL': 'http://provider.example/v1'},
                   {'AI_GATEWAY_BASE_URL': 'https://user:operator-secret@provider.example/v1'},
                   {'AI_GATEWAY_BASE_URL': 'https://provider.example:bad/v1'},
                   {'AI_GATEWAY_BASE_URL': 'https://provider.example/v1?key=operator-secret'},
                   {'AI_GATEWAY_BASE_URL': 'https://provider.example/v1#fragment'},
                   {'LLM_FIXTURE_CONNECT_TIMEOUT': 'nan'}, {'LLM_FIXTURE_READ_TIMEOUT': '0'})
        for changes in invalid:
            with self.subTest(fields=tuple(changes)):
                env = valid | changes if changes else {}
                with self.assertRaisesRegex(ValueError, '^invalid LLM receipt fixture configuration$'):
                    receiver.Config.from_env(env)
        self.assertNotIn('operator-secret', repr(receiver.Config.from_env(valid)))


if __name__ == '__main__':
    unittest.main()
