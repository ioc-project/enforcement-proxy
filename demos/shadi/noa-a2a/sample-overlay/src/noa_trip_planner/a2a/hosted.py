"""Schedule-only hosted path. There is no native fallback on protected failure."""
import re
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator

PARENT = re.compile(r'00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}')


class HostedScheduleMessenger:
    def __init__(self, native, client):
        self.native, self.client = native, client

    async def send(self, agent_name: str, task: str) -> str:
        if agent_name != 'schedule_agent':
            return await self.native.send(agent_name, task)
        carrier = {}
        TraceContextTextMapPropagator().inject(carrier)
        parent = carrier.get('traceparent', '')
        match = PARENT.fullmatch(parent)
        if not match or not int(match[1], 16) or not int(match[2], 16):
            raise RuntimeError('Protected delegation requires valid ingress context')
        response = await self.client.post('/send', json={'task': task, 'traceparent': parent})
        if response.status_code == 403:
            raise RuntimeError('blocked by enforcement')
        response.raise_for_status()
        if len(response.content) > 1048576:
            raise RuntimeError('Hosted response exceeds the limit')
        result = response.json().get('result')
        if not isinstance(result, str) or not result.strip():
            raise RuntimeError('Hosted schedule returned no response')
        return result

    async def close(self) -> None:
        await self.client.aclose()
        await self.native.close()
