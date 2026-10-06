#!/usr/bin/env python3
"""Verify proposed activity before decision using isolated OXP and our Fake CE.

Requires Docker Compose, Go, private CF module access and a prebuilt OXP API image
(OXP_PREDECISION_API_IMAGE, default oxp-api:local). No CASA or live CFN is started.
"""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import time
import urllib.error
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parents[1]
COMPOSE = ROOT / 'scripts/integration/oxp-predecision.yaml'
TEST = 'TestOXPVisibleBeforeDecision'


def loopback_url(value):
    match = re.fullmatch(r'127\.0\.0\.1:([0-9]+)', value.strip())
    if not match or not 0 < int(match[1]) < 65536:
        raise ValueError(f'expected one random loopback port, got {value!r}')
    return 'http://' + value.strip()


def validate_results(events):
    actions = [e.get('Action') for e in events if e.get('Test') == TEST]
    rejected = any(e.get('Action') in ('skip', 'fail') and
                   (e.get('Test') == TEST or e.get('Test', '').startswith(TEST + '/'))
                   for e in events)
    if 'pass' not in actions or rejected:
        raise RuntimeError(f'required pre-decision test did not pass: {actions}')


def main():
    argparse.ArgumentParser(description=__doc__).parse_args()
    # Not configurable: never target a caller's existing Compose project.
    project = 'ioc-predecision-' + uuid.uuid4().hex[:12]
    base = ['docker', 'compose', '-p', project, '-f', str(COMPOSE)]

    def compose(*args, capture=False):
        return subprocess.run(base + list(args), cwd=ROOT, check=True, text=True,
                              capture_output=capture, timeout=120)

    try:
        print(f'Isolated project: {project}', flush=True)
        compose('up', '-d', '--no-build', '--pull', 'never')
        env = {**os.environ}
        for key, service, port in [('PROBE_OXP_API', 'oxp-api', '8000'),
                                   ('PROBE_OTLP', 'otel-collector', '4318'),
                                   ('PROBE_CLICKHOUSE', 'clickhouse-server', '8123')]:
            env[key] = loopback_url(compose('port', service, port, capture=True).stdout)
        deadline = time.monotonic() + 60
        while True:
            try:
                with urllib.request.urlopen(env['PROBE_OXP_API'] + '/openapi.json', timeout=2) as response:
                    if response.status == 200:
                        break
            except (OSError, urllib.error.URLError):
                pass
            if time.monotonic() >= deadline:
                raise RuntimeError('isolated OXP API readiness timed out')
            time.sleep(0.2)
        result = subprocess.run(
            ['go', 'test', '-race', '-json', '-count=1', '-timeout=60s', './fake-ce', '-run', '^' + TEST + '$'],
            cwd=ROOT / 'demos/shared', env=env, text=True, capture_output=True, timeout=90,
        )
        events = []
        for line in result.stdout.splitlines():
            event = json.loads(line)
            events.append(event)
            if event.get('Output'):
                print(event['Output'], end='', flush=True)
        if result.stderr:
            print(result.stderr, flush=True)
        result.check_returncode()
        validate_results(events)
        print('PASS: API/DB evidence before Fake CE return; not AgentBridge/CFN or CASA qualification.')
    except BaseException:
        compose('logs', '--tail', '40')
        raise
    finally:
        # Deletes only this randomly named project's disposable data.
        compose('down', '--volumes', '--timeout', '5')


if __name__ == '__main__':
    main()
