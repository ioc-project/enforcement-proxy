import json
from pathlib import Path
import sys
import tempfile
import socket
import threading
import time
import unittest

import httpx

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import hosted_agent


class Stream(httpx.SyncByteStream):
    def __init__(self, chunks, delay=0):
        self.chunks, self.delay = chunks, delay
        self.reads = 0
        self.closed = False

    def __iter__(self):
        for chunk in self.chunks:
            time.sleep(self.delay)
            self.reads += 1
            yield chunk

    def close(self):
        self.closed = True


class ResponseBoundsTests(unittest.TestCase):
    def test_real_planner_can_finish_before_headers_without_one_second_cutoff(self):
        errors = []
        with socket.socket() as listener:
            listener.bind(('127.0.0.1', 0))
            listener.listen()
            listener.settimeout(4)
            def serve():
                try:
                    with listener.accept()[0] as connection:
                        connection.recv(4096)
                        time.sleep(1.1)
                        connection.sendall(b'HTTP/1.1 200 OK\r\nContent-Length: 15\r\n\r\n{"result":"ok"}')
                except Exception as error:
                    errors.append(error)
            worker = threading.Thread(target=serve)
            worker.start()
            try:
                with httpx.Client(timeout=3, trust_env=False) as client:
                    self.assertEqual(hosted_agent.request_json(client,
                        f'http://127.0.0.1:{listener.getsockname()[1]}/ask', {}), {'result': 'ok'})
            finally:
                worker.join(4)
            self.assertFalse(worker.is_alive())
            self.assertEqual(errors, [])

    def call(self, client, schedule):
        if schedule:
            return hosted_agent.request_json(client, 'http://schedule/execute',
                                             {'task': 'morning', 'traceparent': 'parent'})
        with tempfile.TemporaryDirectory() as root:
            planner = hosted_agent.Planner('http://noa', client, Path(root) / 'counts')
            try:
                return planner.ask('morning', 'thread', 'trace')
            finally:
                self.assertEqual(planner.stats()['http_attempts'], 1)

    def test_overflow_closes_stream_without_reading_tail_or_retry(self):
        for schedule in (False, True):
            with self.subTest(schedule=schedule):
                stream = Stream([b'x' * 524288, b'x' * 524288, b'x' * 16384, b'tail'])
                requests = []
                def reply(request):
                    requests.append(request)
                    return httpx.Response(200, stream=stream)
                with httpx.Client(transport=httpx.MockTransport(reply)) as client:
                    with self.assertRaisesRegex(ValueError, 'limit'):
                        self.call(client, schedule)
                self.assertEqual(stream.reads, 3)
                self.assertTrue(stream.closed)
                self.assertEqual(len(requests), 1)

    def test_exact_limit_and_request_contract(self):
        for schedule in (False, True):
            with self.subTest(schedule=schedule):
                body = b'{"result":"ok"}' + b' ' * (1048576 - 15)
                stream = Stream([body[:500000], body[500000:]])
                requests = []
                def reply(request):
                    requests.append(request)
                    return httpx.Response(200, stream=stream)
                with httpx.Client(transport=httpx.MockTransport(reply)) as client:
                    self.assertEqual(self.call(client, schedule), {'result': 'ok'})
                expected = {'task': 'morning', 'traceparent': 'parent'} if schedule else {
                    'question': 'morning', 'thread_id': 'thread', 'debugging': False}
                self.assertEqual(json.loads(requests[0].content), expected)
                self.assertTrue(stream.closed)

    def test_trickling_body_exceeds_overall_deadline(self):
        for schedule in (False, True):
            with self.subTest(schedule=schedule):
                stream = Stream([b' ' * 16384, b' ' * 16384, b'{"result":"late"}'], delay=.03)
                with httpx.Client(timeout=.05, transport=httpx.MockTransport(
                        lambda request: httpx.Response(200, stream=stream))) as client:
                    with self.assertRaises(httpx.TimeoutException):
                        self.call(client, schedule)
                self.assertLess(stream.reads, 3)
                self.assertTrue(stream.closed)

    def test_truncated_body_closes_stream(self):
        stream = Stream([b'{"result":'])
        with httpx.Client(transport=httpx.MockTransport(
                lambda request: httpx.Response(200, stream=stream))) as client:
            with self.assertRaises(ValueError):
                self.call(client, False)
        self.assertTrue(stream.closed)

    def test_protocol_truncation_closes_stream_without_retry(self):
        class Truncated(Stream):
            def __iter__(self):
                yield b'{"result":"partial'
                raise httpx.RemoteProtocolError('incomplete chunked read')
        for schedule in (False, True):
            with self.subTest(schedule=schedule):
                stream = Truncated([])
                requests = []
                def reply(request):
                    requests.append(request)
                    return httpx.Response(200, stream=stream)
                with httpx.Client(transport=httpx.MockTransport(reply)) as client:
                    with self.assertRaises(httpx.RemoteProtocolError):
                        self.call(client, schedule)
                self.assertTrue(stream.closed)
                self.assertEqual(len(requests), 1)

    def test_compressed_response_rejected_before_body_read(self):
        for schedule in (False, True):
            with self.subTest(schedule=schedule):
                stream = Stream([b'not even a valid gzip body'])
                with httpx.Client(transport=httpx.MockTransport(lambda request: httpx.Response(
                        200, headers={'Content-Encoding': 'gzip'}, stream=stream))) as client:
                    with self.assertRaisesRegex(ValueError, 'encoding'):
                        self.call(client, schedule)
                self.assertEqual(stream.reads, 0)
                self.assertTrue(stream.closed)

    def test_real_socket_stream_deadline_and_idle_grace(self):
        # Exercise HTTPTransport/httpcore, including sub-16KiB trickles: the
        # iterator must not wait to fill a 16KiB chunk before checking time.
        for mode in ('trickle', 'stall'):
            with self.subTest(mode=mode):
                ready = threading.Event()
                stop = threading.Event()
                requests = []
                errors = []
                with socket.socket() as listener:
                    listener.bind(('127.0.0.1', 0))
                    listener.listen()
                    listener.settimeout(3)
                    def serve():
                        try:
                            with listener.accept()[0] as connection:
                                connection.settimeout(3)
                                request = bytearray()
                                while b'\r\n\r\n' not in request:
                                    request.extend(connection.recv(4096))
                                requests.append(bytes(request))
                                connection.sendall(b'HTTP/1.1 200 OK\r\nContent-Length: 100000\r\n\r\n')
                                connection.sendall(b' ')
                                ready.set()
                                if mode == 'stall':
                                    stop.wait(3)
                                else:
                                    while not stop.wait(.01):
                                        connection.sendall(b' ')
                        except (BrokenPipeError, ConnectionResetError):
                            pass
                        except Exception as error:
                            errors.append(error)
                        finally:
                            ready.set()
                    worker = threading.Thread(target=serve)
                    worker.start()
                    budget = .15 if mode == 'trickle' else 1.5
                    started = time.monotonic()
                    try:
                        with httpx.Client(timeout=budget, trust_env=False) as client:
                            with self.assertRaises(httpx.TimeoutException):
                                hosted_agent.request_json(client, f'http://127.0.0.1:{listener.getsockname()[1]}/execute', {})
                        elapsed = time.monotonic() - started
                        self.assertTrue(ready.is_set())
                        self.assertLess(elapsed, .7 if mode == 'trickle' else 1.35)
                        self.assertEqual(len(requests), 1)
                    finally:
                        stop.set()
                        worker.join(3)
                    self.assertFalse(worker.is_alive())
                    self.assertEqual(errors, [])
