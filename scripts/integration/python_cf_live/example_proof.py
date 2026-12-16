# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Exercise the installed CLI with only the quickstart files in each app directory."""
import contextlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

import yaml


def exercise(source, fabric, members, verify, *, model='demo', matrix=False):
    env = dict(os.environ, IOC_CF_ENFORCEMENT_ADDRESS=fabric['fabric']['enforcement_address'],
               MODEL_URL=fabric['providers'][0]['url'], MODEL_NAME=model, OPENAI_API_KEY='local-fixture',
               OTEL_TRACES_EXPORTER='none', OTEL_METRICS_EXPORTER='none', OTEL_LOGS_EXPORTER='none',
               LANGSMITH_TRACING='false', LANGCHAIN_TRACING_V2='false')
    env.pop('PYTHONPATH', None)

    def cli(*args, code=0):
        result = subprocess.run(['ioc-proxy-cli', *args, '-f', 'ioc.yaml'], env=env, text=True,
                                capture_output=True, timeout=120)
        assert result.returncode == code, (args, result.returncode, result.stderr[-500:])
        if code == 1:
            assert 'HTTP 403' in result.stderr or 'Error code: 403' in result.stderr, result.stderr[-350:]
        return result.stdout

    scenarios = [('single', ['two']), ('plain_agents', ['two', 'one']),
                 ('langchain_agents', ['two', 'one']), ('langgraph_agents', ['two', 'one']),
                 ('app', ['three', 'two', 'one']), ('blocked', ['denied'])]
    results = {}
    if matrix:
        scenarios.pop()  # Repeat each positive workflow with a blocked researcher.
        scenarios += [(name, ['three', 'denied'] if name == 'app' else ['denied']) for name, _ in scenarios]
    for name, expected in scenarios:
        blocked = 'denied' in expected
        print('Installed CLI', name, 'deny' if blocked else 'allow', flush=True)
        with tempfile.TemporaryDirectory() as directory, contextlib.chdir(directory):
            spec = 'radar-python.yaml' if name == 'app' else 'python.yaml'
            config = yaml.safe_load((source / spec).read_text())
            config['mas']['id'] = fabric['mas']['id']
            keys = dict(researcher='denied' if blocked else 'two', supervisor='one', analyst='three')
            if name == 'single':
                config['agents'] = [a for a in config['agents'] if a['key'] == 'researcher']
            for agent in config['agents']:
                agent['id'] = members[keys[agent['key']]]
            config['providers'][0]['id'] = members['model']
            config.pop('mcp_servers', None)
            config['proxy'] = {'environment': {'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'true'}}
            config['runtime']['port'] = fabric['runtime']['port']
            if name != 'app':
                shutil.copy(source / 'plain_agents.py', '.')
            if name == 'single':
                config['runtime']['command'] = ['python3', '-c', 'from plain_agents import run, research; run(research)']
            if name in ('langchain_agents', 'langgraph_agents', 'app'):
                shutil.copy(source / (name + '.py'), '.')
                config['runtime']['command'] = ['python3', name + '.py']
                if name == 'app':
                    config['runtime']['command'].insert(0, 'opentelemetry-instrument')
            Path('ioc.yaml').write_text(yaml.safe_dump(config))
            assert json.loads(cli('doctor'))['ready']
            assert json.loads(cli('plan'))['infra'] == 'python'
            assert not json.loads(cli('doctor', '--live', code=2))['ready']
            assert not Path('.ioc-proxy-cli').exists()
            gateway = json.loads(cli('up'))
            try:
                assert gateway['phase'] == 'Listening' and gateway == json.loads(cli('up'))
                report = json.loads(cli('doctor', '--live'))
                assert report['ready'] and not report['enforcement_verified']
                if matrix:
                    subprocess.run(['python3', Path(__file__).resolve().with_name('isolation.py')],
                                   env=dict(env, IOC_PYTHON_CLIENTS=gateway['IOC_PYTHON_CLIENTS']),
                                   check=True, timeout=20)
                output = cli('run', code=1 if blocked else 0)
                results.setdefault(name, []).append(verify(output, expected))
            finally:
                cli('down')
            assert json.loads(cli('status'))['phase'] == 'Stopped'
            assert not list(Path('.ioc-proxy-cli').rglob('*.key'))
    return results
