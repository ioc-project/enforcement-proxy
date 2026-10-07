"""Simulated SRE remediation inside the SHADi worker sandbox; never changes infrastructure."""
import json
from pathlib import Path

from sandbox_stdio import serve


def execute(prompt):
    envelope = json.loads(prompt)
    trace = envelope['trace_id']
    path = Path('/tmp/executions.json')
    counts = json.loads(path.read_text()) if path.exists() else {'http_attempts': 0, 'by_trace': {}}
    counts['http_attempts'] += 1
    counts['by_trace'][trace] = counts['by_trace'].get(trace, 0) + 1
    path.write_text(json.dumps(counts))
    return f"Remediation completed (simulation): {envelope['message']}"


if __name__ == '__main__':
    serve(execute)
