#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Qualify request and response gates using NOA's actual HTTP A2A client and agents.

The response-deny case temporarily adds a source/destination-scoped content rule
matching every nonempty result. This makes the native enforcement test independent
of model wording. CFN/CE binaries and images stay fixed; the policy is restored.
"""
import json
from pathlib import Path
import subprocess
import time
from urllib.request import urlopen
import uuid

from docker_context import container_for_service
from deployment_identity import load_envoy_identity
from shadi_audit import recent_records

ROOT = Path(__file__).resolve().parents[4]
from noa_response_gates import CLIENT, qualify


def command(*args, **kwargs):
    return subprocess.check_output(list(args), text=True, **kwargs).strip()


def counter():
    code = "import json,urllib.request;print(json.dumps(json.load(urllib.request.urlopen('http://127.0.0.1:8000/execution-count'))))"
    return json.loads(command('docker', 'exec', container_for_service('noa-schedule-agent'), '/app/bin/python', '-c', code))


def invoke(question):
    result = subprocess.run(['docker', 'exec', '-i', container_for_service('noa-moderator'), '/app/bin/python', '-', question],
                            input=CLIENT, text=True, capture_output=True, timeout=180)
    assert result.returncode == 0, result.stderr[-2000:]
    return json.loads(result.stdout.strip().splitlines()[-1])


def main():
    identities = load_envoy_identity()
    ce = container_for_service('ioc-scale-cf-demo-ce')
    info = json.loads(command('docker', 'inspect', ce))[0]
    policy = Path(next(m['Source'] for m in info['Mounts'] if m['Destination'] == '/etc/demo-ce/config.json'))
    out = ROOT / 'integration-results/noa' / ('noa-response-gates-' + str(uuid.uuid4()))
    out.mkdir(parents=True)
    evidence = {'passed': False, 'cases': [], 'ce_image_before': info['Image']}

    def restart():
        command('docker', 'restart', ce)
        for _ in range(60):
            try:
                with urlopen('http://127.0.0.1:18000/readyz', timeout=1) as response:
                    if response.status == 200:
                        return
            except OSError:
                pass
            time.sleep(.5)
        raise AssertionError('CE did not become ready')

    try:
        qualify(identities, policy.read_bytes,
                lambda value: policy.write_bytes(value.encode() if isinstance(value, str) else value),
                restart, counter, invoke, recent_records, evidence, expected_hops=1)
    finally:
        evidence['ce_image_after'] = json.loads(command('docker', 'inspect', ce))[0]['Image']
        assert evidence['ce_image_before'] == evidence['ce_image_after'], 'CE image changed'
        (out / 'evidence.json').write_text(json.dumps(evidence, indent=2) + '\n')
        print('Evidence:', out / 'evidence.json', flush=True)


if __name__ == '__main__':
    main()
