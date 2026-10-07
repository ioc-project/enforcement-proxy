"""Schedule-only hosted path. There is no native fallback on protected failure."""
import re
import asyncio
import json
import httpx
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator

PARENT = re.compile(r'00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}')


class HostedScheduleMessenger:
    def __init__(self, native, client, timeout_seconds=None):
        self.native, self.client = native, client
        self.timeout_seconds = timeout_seconds if timeout_seconds is not None else client.timeout.read
        if self.timeout_seconds is None:
            self.timeout_seconds = 120.0

    async def send(self, agent_name: str, task: str) -> str:
        if agent_name != 'schedule_agent':
            return await self.native.send(agent_name, task)
        carrier = {}
        TraceContextTextMapPropagator().inject(carrier)
        parent = carrier.get('traceparent', '')
        match = PARENT.fullmatch(parent)
        if not match or not int(match[1], 16) or not int(match[2], 16):
            raise RuntimeError('Protected delegation requires valid ingress context')
        try:
            async with asyncio.timeout(self.timeout_seconds):
                async with self.client.stream('POST', '/send', json={'task': task, 'traceparent': parent},
                                              headers={'Accept-Encoding': 'identity'}) as response:
                    if response.status_code == 403:
                        raise RuntimeError('blocked by enforcement')
                    if response.status_code != 200:
                        raise RuntimeError('Hosted schedule unavailable')
                    if response.headers.get('content-encoding', 'identity').strip().lower() != 'identity':
                        raise RuntimeError('Hosted response uses unsupported content encoding')
                    body = bytearray()
                    if response.is_stream_consumed:
                        if len(response.content) > 1048576:
                            raise RuntimeError('Hosted response exceeds the limit')
                        chunks = response.aiter_bytes(chunk_size=16384)
                    else:
                        chunks = response.aiter_raw(chunk_size=16384)
                    async for chunk in chunks:
                        if len(body) + len(chunk) > 1048576:
                            raise RuntimeError('Hosted response exceeds the limit')
                        body.extend(chunk)
                    result = json.loads(body).get('result')
        except (httpx.RequestError, TimeoutError) as error:
            raise RuntimeError('Hosted schedule unavailable') from error
        if not isinstance(result, str) or not result.strip():
            raise RuntimeError('Hosted schedule returned no response')
        return result

    async def close(self) -> None:
        await self.client.aclose()
        await self.native.close()
