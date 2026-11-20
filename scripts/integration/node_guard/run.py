#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Opt-in isolated Linux kernel/CNI fixtures; no existing cluster or CF/model calls."""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import uuid

ROOT = Path(__file__).resolve().parents[3]
HERE = Path(__file__).resolve().parent


def command(args, **kwargs):
    return subprocess.run(args, check=True, capture_output=True, text=True, timeout=240, **kwargs).stdout


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    if os.environ.get('DOCKER_HOST') and not os.environ['DOCKER_HOST'].startswith('unix://'):
        raise ValueError('qualification requires a local Docker Unix socket')
    context = json.loads(command(['docker', 'context', 'inspect']))[0]
    if not context['Endpoints']['docker']['Host'].startswith('unix://'):
        raise ValueError('refusing a remote Docker context')
    arch = command(['docker', 'info', '--format', '{{.Architecture}}']).strip()
    architecture = {'aarch64': 'arm64', 'arm64': 'arm64', 'x86_64': 'amd64', 'amd64': 'amd64'}[arch]
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, GOOS='linux', GOARCH=architecture, CGO_ENABLED='0', GOMAXPROCS='2', GOFLAGS='-p=2')
    with tempfile.TemporaryDirectory(prefix='ioc-node-guard-fixture-') as directory:
        stage = Path(directory)
        for name in ('socket_probe.py', 'cni_probe.py', 'spoof_probe.py', 'ipc_probe.py'):
            shutil.copyfile(HERE / name, stage / name)
        for binary in ('ioc-node-guard', 'ioc-proxy-entrypoint'):
            command(['go', 'build', '-o', str(stage / binary), './cmd/' + binary], cwd=ROOT / 'backend', env=env)
        build = command(['docker', 'build', '-t', 'ioc-node-guard-fixture:validation', str(HERE)])
        (output / 'image-build.log').write_text(build)
        reports = []
        for label, script, extra, arguments in (
            ('envoy', 'socket_probe.py', [], ['envoy']),
            ('shadi-ipc', 'socket_probe.py', [], ['shadi-ipc']),
            ('admin-spoof', 'spoof_probe.py', [], []),
            ('ipc-permissions', 'ipc_probe.py', [], []),
            ('cni-startup', 'cni_probe.py', ['--cap-add', 'SYS_ADMIN', '--security-opt', 'seccomp=unconfined'], []),
        ):
            name = 'ioc-node-guard-' + uuid.uuid4().hex
            try:
                body = command(['docker', 'run', '--rm', '--name', name, '--network', 'none', '--cap-add', 'NET_ADMIN',
                    '--sysctl', 'net.ipv6.conf.all.disable_ipv6=0', *extra, '-v', str(stage) + ':/test:ro',
                    'ioc-node-guard-fixture:validation', 'python', '/test/' + script, *arguments])
                report = json.loads(body.strip().splitlines()[-1])
                reports.append({'case': label, 'result': report})
                (output / (label + '.json')).write_text(json.dumps(report, indent=2) + '\n')
            finally:
                subprocess.run(['docker', 'rm', '-f', name], capture_output=True, timeout=30)
        summary = {'passed': True, 'architecture': architecture, 'scope': 'isolated Linux namespaces, veth and synthetic Kubernetes API; not live Istio/Kubernetes/CFN/NOA qualification', 'cases': reports}
        (output / 'summary.json').write_text(json.dumps(summary, indent=2) + '\n')
        print(json.dumps({'passed': True, 'cases': [r['case'] for r in reports], 'output': str(output)}))


if __name__ == '__main__':
    main()
