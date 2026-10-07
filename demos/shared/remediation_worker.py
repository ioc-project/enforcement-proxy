"""Simulated SRE remediation inside the SHADi worker sandbox; never changes infrastructure."""
import json
from pathlib import Path


def summary(message):
    # Stdio framing is capped at 64 KiB. Echo only a bounded human-readable
    # summary; the full proposed/received message remains in OXP and audit.
    preview = message[:256] + ('…' if len(message) > 256 else '')
    return f'Remediation completed (simulation): {preview}'


def execute(prompt):
    envelope = json.loads(prompt)
    trace = envelope['trace_id']
    path = Path('/tmp/executions.json')
    counts = json.loads(path.read_text()) if path.exists() else {'http_attempts': 0, 'by_trace': {}}
    counts['http_attempts'] += 1
    counts['by_trace'][trace] = counts['by_trace'].get(trace, 0) + 1
    path.write_text(json.dumps(counts))
    return summary(envelope['message'])


if __name__ == '__main__':
    from sandbox_stdio import serve
    serve(execute)
