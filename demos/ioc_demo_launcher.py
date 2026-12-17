# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Editable checkout integration for the application-owned demo lifecycle."""
import os
from pathlib import Path
import subprocess
import sys

from ioc_proxy_cli.errors import SetupError


DEMOS = Path(__file__).resolve().parent
DIRECTORIES = {'docker-compose': 'docker-compose', 'kubernetes': 'mini-kube'}
COMMON = {'up', 'down', 'doctor', 'status', 'verify', 'logs', 'build', 'attach', 'register-ce'}
EXTRA = {
    ('noa', 'docker-compose'): {'config', 'images', 'execution-containers', 'cf-start', 'cf-stop', 'test'},
    ('noa', 'kubernetes'): {'template', 'images', 'execution-containers', 'cf-start', 'cf-stop', 'test',
                            'port-forward', 'cluster-up', 'mcp-verify', 'response-verify'},
    ('example-mas', 'docker-compose'): {'config', 'runtime-test', 'smoke'},
    ('example-mas', 'kubernetes'): {'config', 'template', 'images', 'execution-containers', 'cluster-up',
                                   'port-forward', 'runtime-test'},
}


def launch(config, action, *, dry_run):
    data = config.data
    name, infra, adapter = data['name'], data['infra'], data['adapter']
    if (name, infra) not in EXTRA or action not in COMMON | EXTRA[name, infra]:
        raise SetupError('unsupported demo or application operation', 'arguments')
    owner = DEMOS / DIRECTORIES[infra] / name
    if name == 'example-mas':
        script = owner / 'scripts/run.py'
        command = [sys.executable, str(script), action, '--adapter', adapter]
    elif infra == 'kubernetes':
        script = owner / 'runtime/run.py'
        command = [sys.executable, str(script), 'serve' if action == 'port-forward' else action]
    else:
        script = DEMOS.parent / 'scripts/demos/run-noa-docker.sh'
        command = ['bash', str(script), action, adapter]
    if config.path.resolve().parent != owner or not script.is_file():
        raise SetupError('Use the matching demo directory and install -e ./demos from that checkout')
    bootstrap = data['mas']['mode'] == 'register'
    if dry_run:
        steps = ['stop-application-and-retire-proxy']
        if action == 'up':
            steps = ['prepare-application', 'start-platform']
            if bootstrap:
                steps.extend(['register-or-reuse-mas', 'prepare-ce', 'enroll-and-activate'])
        return {'steps': steps}
    env = dict(os.environ, PYTHON=sys.executable, DEMO_ADAPTER=adapter, DEMO_BOOTSTRAP='yes' if bootstrap else 'no')
    # Keep the launcher's diagnostics separate from the CLI's JSON response.
    result = subprocess.run(command, cwd=DEMOS.parent, env=env, stdout=2)
    if result.returncode:
        raise SetupError(f'{name} {action} failed (exit {result.returncode})', 'application_failed')
    return {'completed': True, 'ready': True} if action == 'doctor' else {'completed': True}
