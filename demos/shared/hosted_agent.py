"""Destination operations. NOA networking is trusted-host work, not sandboxed."""
import json
import os
from pathlib import Path
import sys

import httpx


def record_execution(path: Path, trace: str) -> dict:
    import fcntl
    with path.open('a+') as file:
        fcntl.flock(file, fcntl.LOCK_EX)
        file.seek(0)
        raw = file.read()
        counts = json.loads(raw) if raw else {'http_attempts': 0, 'by_trace': {}}
        counts['http_attempts'] += 1
        counts['by_trace'][trace] = counts['by_trace'].get(trace, 0) + 1
        file.seek(0)
        file.truncate()
        json.dump(counts, file)
        file.flush()
        return counts


class Planner:
    def __init__(self, url: str, client: httpx.Client, counter: Path):
        self.url, self.client, self.counter = url.rstrip('/'), client, counter

    def stats(self):
        return json.loads(self.counter.read_text()) if self.counter.exists() else {'http_attempts': 0, 'by_trace': {}}

    def ask(self, question: str, thread_id: str, trace: str) -> dict:
        record_execution(self.counter, trace)
        response = self.client.post(self.url + '/ask', json={
            'question': question, 'thread_id': thread_id, 'debugging': False})
        response.raise_for_status()
        if len(response.content) > 1048576:
            raise ValueError('NOA response exceeds the limit')
        result = response.json()
        if not isinstance(result, dict):
            raise ValueError('NOA response must be an object')
        return result


if __name__ == '__main__':
    from sandbox_stdio import serve
    schedule = os.environ.get('HOSTED_SCENARIO') == 'noa-schedule'
    client = httpx.Client(transport=httpx.HTTPTransport(uds='/run/hosted-schedule/schedule.sock') if schedule else None,
                         timeout=150, follow_redirects=False, trust_env=False)
    planner = Planner(os.environ.get('NOA_URL', 'http://schedule'), client, Path('/tmp/executions.json'))
    def execute(prompt):
        envelope = json.loads(prompt)
        message = envelope['message']
        if schedule:
            # Count real schedule execution in NOA, not the authorization or callback attempt here.
            response = client.post('http://schedule/execute', json={
                'task': message['question'], 'traceparent': envelope['activity_traceparent']})
            response.raise_for_status()
            return response.json()
        return planner.ask(message['question'], message['thread_id'], envelope['trace_id'])
    try:
        serve(execute)
    finally:
        planner.client.close()
