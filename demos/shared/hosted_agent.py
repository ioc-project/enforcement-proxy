"""Destination operations. NOA networking is trusted-host work, not sandboxed."""
import json
import os
from pathlib import Path
import sys
import time

import httpx


class DeadlineStream(httpx.SyncByteStream):
    """Check each underlying read, including partial iterator chunks."""

    def __init__(self, stream, deadline, request):
        self.stream, self.deadline, self.request = stream, deadline, request

    def check_deadline(self):
        if time.monotonic() >= self.deadline:
            raise httpx.ReadTimeout('NOA response deadline exceeded', request=self.request)

    def __iter__(self):
        chunks = iter(self.stream)
        while True:
            self.check_deadline()
            try:
                chunk = next(chunks)
            except StopIteration:
                self.check_deadline()
                return
            self.check_deadline()
            yield chunk

    def close(self):
        self.stream.close()


def request_json(client: httpx.Client, url: str, payload: dict) -> dict:
    """Cap the uncompressed body at 1MiB and check a monotonic deadline.

    Sync HTTPX cannot interrupt an in-flight read through its public API.
    Its fixed idle-read timeout is min(budget, 1s), so body reads can exceed
    the overall deadline by at most that grace. This is not a hard deadline
    for trickling response headers or custom transports ignoring timeouts.
    """
    budget = client.timeout.read
    if budget is None:
        budget = 150.0
    deadline = time.monotonic() + budget
    timeout = httpx.Timeout(**{
        name: min(value, budget) if value is not None else budget
        for name, value in client.timeout.as_dict().items()
    })
    # A real planner may spend most of its budget computing before headers.
    # Do not apply the short body-idle grace while it is still working.
    with client.stream('POST', url, json=payload, timeout=timeout,
                       headers={'Accept-Encoding': 'identity'}) as response:
        response.raise_for_status()
        if response.headers.get('content-encoding', 'identity').strip().lower() != 'identity':
            raise ValueError('NOA response uses unsupported content encoding')
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise httpx.ReadTimeout('NOA response deadline exceeded', request=response.request)
        # httpcore captures this value at the FIRST body read, before its loop.
        # Setting it here works; mutating it between chunks would not.
        response.request.extensions['timeout']['read'] = min(remaining, 1.0)
        body = bytearray()
        if response.is_stream_consumed:
            # Some injected transports supply a response already in memory.
            if len(response.content) > 1048576:
                raise ValueError('NOA response exceeds the limit')
            chunks = response.iter_bytes(chunk_size=16384)
        else:
            response.stream = DeadlineStream(response.stream, deadline, response.request)
            chunks = response.iter_raw(chunk_size=16384)
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise httpx.ReadTimeout('NOA response deadline exceeded', request=response.request)
            try:
                chunk = next(chunks)
            except StopIteration:
                if time.monotonic() >= deadline:
                    raise httpx.ReadTimeout('NOA response deadline exceeded', request=response.request)
                break
            if time.monotonic() >= deadline:
                raise httpx.ReadTimeout('NOA response deadline exceeded', request=response.request)
            if len(body) + len(chunk) > 1048576:
                raise ValueError('NOA response exceeds the limit')
            body.extend(chunk)
        result = json.loads(body)
        if not isinstance(result, dict):
            raise ValueError('NOA response must be an object')
        return result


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
        return request_json(self.client, self.url + '/ask', {
            'question': question, 'thread_id': thread_id, 'debugging': False})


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
            return request_json(client, 'http://schedule/execute', {
                'task': message['question'], 'traceparent': envelope['activity_traceparent']})
        return planner.ask(message['question'], message['thread_id'], envelope['trace_id'])
    try:
        serve(execute)
    finally:
        planner.client.close()
