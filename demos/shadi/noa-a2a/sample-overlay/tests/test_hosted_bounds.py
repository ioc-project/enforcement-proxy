import asyncio
import httpx
import pytest
from opentelemetry.context import attach, detach
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator
from noa_trip_planner.a2a.hosted import HostedScheduleMessenger


class Stream(httpx.AsyncByteStream):
    def __init__(self, chunks, delay=0):
        self.chunks, self.delay = chunks, delay
        self.reads = 0
        self.closed = False

    async def __aiter__(self):
        for chunk in self.chunks:
            await asyncio.sleep(self.delay)
            self.reads += 1
            yield chunk

    async def aclose(self):
        self.closed = True


class Native:
    async def send(self, *args):
        pytest.fail('Protected request fell back to native')


@pytest.mark.asyncio
@pytest.mark.parametrize('kind', ['overflow', 'deadline', 'truncated', 'protocol', 'exact', 'blocked', 'compressed'])
async def test_hosted_stream_bounds_and_closure(kind):
    chunks = {
        'overflow': [b'x' * 524288, b'x' * 524288, b'x' * 16384, b'tail'],
        'deadline': [b' ' * 16384, b' ' * 16384, b'{"result":"late"}'],
        'truncated': [b'{"result":'],
        'protocol': [b'{"result":'],
        'exact': [b'{"result":"ok"}' + b' ' * (1048576 - 15)],
        'blocked': [b'body must not be read'],
        'compressed': [b'not even a valid gzip body'],
    }
    stream = Stream(chunks[kind], .03 if kind == 'deadline' else 0)
    if kind == 'protocol':
        class Truncated(Stream):
            async def __aiter__(self):
                yield b'{"result":"partial'
                raise httpx.RemoteProtocolError('incomplete chunked read')
        stream = Truncated([])
    requests = []
    def reply(request):
        requests.append(request)
        return httpx.Response(403 if kind == 'blocked' else 200, stream=stream,
                              headers={'Content-Encoding': 'gzip'} if kind == 'compressed' else {})
    token = attach(TraceContextTextMapPropagator().extract({
        'traceparent': '00-11111111111111111111111111111111-2222222222222222-01'}))
    try:
        async with httpx.AsyncClient(base_url='http://hosted', timeout=.05,
                                     transport=httpx.MockTransport(reply)) as client:
            messenger = HostedScheduleMessenger(Native(), client)
            if kind == 'exact':
                assert await messenger.send('schedule_agent', 'morning') == 'ok'
            else:
                with pytest.raises((RuntimeError, ValueError)):
                    await messenger.send('schedule_agent', 'morning')
        assert stream.closed
        assert len(requests) == 1
        if kind == 'overflow':
            assert stream.reads == 3
        if kind == 'deadline':
            assert stream.reads < 3
        if kind in ('blocked', 'compressed'):
            assert stream.reads == 0
    finally:
        detach(token)
