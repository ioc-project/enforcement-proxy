import importlib.util
from pathlib import Path
import unittest

import httpx
from opentelemetry.context import attach, detach
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator

MODULE = Path(__file__).resolve().parents[2] / 'docker-compose/noa-a2a/sample-overlay/src/noa_trip_planner/a2a/hosted.py'


class Native:
    def __init__(self):
        self.requests = []
    async def send(self, name, task):
        self.requests.append((name, task))
        return 'native itinerary'
    async def close(self):
        pass


class HostedScheduleTests(unittest.IsolatedAsyncioTestCase):
    async def test_http_failure_is_typed_unavailability_without_native_fallback(self):
        module = self.load()
        native = Native()
        client = httpx.AsyncClient(transport=httpx.MockTransport(lambda _: httpx.Response(503)), base_url='http://hosted')
        messenger = module.HostedScheduleMessenger(native, client)
        token = attach(TraceContextTextMapPropagator().extract({'traceparent': '00-11111111111111111111111111111111-2222222222222222-01'}))
        try:
            with self.assertRaisesRegex(RuntimeError, 'unavailable'):
                await messenger.send('schedule_agent', 'morning')
            self.assertEqual(native.requests, [])
        finally:
            detach(token)
            await messenger.close()

    def load(self):
        spec = importlib.util.spec_from_file_location('hosted_schedule', MODULE)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module

    async def test_schedule_uses_hosted_and_other_specialists_use_native(self):
        module = self.load()
        native = Native()
        def reply(request):
            self.assertEqual(request.url.path, '/send')
            return httpx.Response(200, json={'result': 'real schedule'})
        client = httpx.AsyncClient(transport=httpx.MockTransport(reply), base_url='http://hosted')
        messenger = module.HostedScheduleMessenger(native, client)
        token = attach(TraceContextTextMapPropagator().extract({'traceparent': '00-11111111111111111111111111111111-2222222222222222-01'}))
        try:
            self.assertEqual(await messenger.send('schedule_agent', 'morning'), 'real schedule')
            self.assertEqual(await messenger.send('itinerary_agent', 'trip'), 'native itinerary')
            self.assertEqual(native.requests, [('itinerary_agent', 'trip')])
        finally:
            detach(token)
            await messenger.close()

    async def test_schedule_cannot_fallback_when_context_is_missing(self):
        module = self.load()
        native = Native()
        async with httpx.AsyncClient(base_url='http://hosted') as client:
            messenger = module.HostedScheduleMessenger(native, client)
            with self.assertRaises(RuntimeError):
                await messenger.send('schedule_agent', 'morning')
            self.assertEqual(native.requests, [])
