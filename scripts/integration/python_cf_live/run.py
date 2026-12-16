# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Isolated Docker Desktop test. Minikube mode requires a separate test kubeconfig."""
import argparse
from collections import Counter
import contextlib
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import re
import secrets
import socket
import subprocess
import sys
import tempfile
import threading
import time
from unittest.mock import patch
from urllib.request import urlopen

import yaml

HERE = Path(__file__).resolve().parent
SRC = HERE.parents[2] / 'cli/src'
sys.path.insert(0, str(SRC))
from ioc_proxy_cli import local as host_runtime, management, workloads
from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.api import Setup


class Upstream(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        data = json.loads(self.rfile.read(int(self.headers['content-length'])))
        self.server.calls.append((self.path, self.headers['traceparent'].split('-')[2]))
        if self.path == '/v1/chat/completions':
            content = '{"choice_index":1}' if 'choice_index' in str(data['messages'][-1]) else 'Test answer.\nDECISION: 1'
            message = dict(role='assistant', content=content)
            out = dict(id='chatcmpl-1', object='chat.completion', model=data['model'], created=1,
                       choices=[dict(index=0, message=message, finish_reason='stop')])
        elif self.path == '/mcp':
            out = dict(jsonrpc='2.0', id=data['id'], result={'content': []})
        else:
            return self.send_error(404)
        body = json.dumps(out).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def run(*args, env=None):
    return subprocess.check_output(args, text=True, env=env, timeout=180).strip()


def platform():
    # Only the three CF services required for identity policy. No SCOPE, UI or
    # cloud credentials. Pin the builds used for the qualification.
    db, mgmt, cfn = 'ioc-scale-db', 'ioc-scale-cf-mgmt-svc', 'ioc-scale-cfn-svc'
    names = {db: 'b5b0c7140d256dac65b6d3e9a0799f4222597809f167061e405a5cb287026eec',
             mgmt: 'fc9da894ee36d0855e9eb039c6d969363e4c397b1e9117d26db0ac722526bc40',
             cfn: '97066fddd8c75738320ce20590fba523ebb6895a446e60ebb48fc9cc6b8fe2f0'}
    source = yaml.safe_load((SRC / 'ioc_proxy_cli/assets/platform/docker-compose.yml').read_text())['services']
    services = {name: source[name] for name in names}
    for name, svc in services.items():
        svc['image'] = f'ghcr.io/ioc-project/{name}@sha256:{names[name]}'
        svc.pop('restart', None)
        svc.pop('volumes', None)
        svc['ports'] = ['127.0.0.1::' + s.split(':')[-1] for s in svc['ports']] if name != db else []
        svc['healthcheck'].update(interval='2s', retries=30, start_period='4s')
        svc.get('depends_on', {}).pop('ioc-scale-db-init', None)
    services[db]['volumes'] = ['./init.sql:/docker-entrypoint-initdb.d/02-app.sql:ro']
    services[db]['tmpfs'] = ['/var/lib/postgresql/data']
    services[mgmt]['environment'].append('JWT_SECRET_KEY=' + secrets.token_hex(32))
    services['ce'] = {
        'image': 'ghcr.io/ioc-project/ioc-scale-cf-demo-ce/demo-ce@sha256:3e02dbd3a8d45b31ad410b29073f82be6bcc513b661976ac8a40d9af78576c01',
        'environment': dict(CFN_URL='http://ioc-scale-cfn-svc:9002', ADVERTISED_GRPC_ADDRESS='ce:18001',
                            CE_NAME='radar-ce', CE_VERSION='1.0.0', CE_TYPE='CASA', CE_CONFIG_FILE='/config.json',
                            SCOPE_API_URL=''),
        'volumes': ['./policy.json:/config.json:ro']}
    Path('init.sql').write_text('CREATE DATABASE cfn_mgmt; CREATE DATABASE cfn_audit;')
    Path('init.sql').chmod(0o644)
    Path('compose.json').write_text(json.dumps(dict(services=services)))
    Path('.env').write_text('IOC_SCALE_DB_USER=ioc\nCFN_NAME=default-cfn\nCFN_DEV_MODE=true\n'
                            'HEARTBEAT_INTERVAL_SECONDS=2\nADMIN_USER_PASSWORD=' + secrets.token_hex(22)
                            + 'a1A!\nIOC_SCALE_DB_PASSWORD=' + secrets.token_hex(22) + '\n')


def until(operation):
    for _ in range(40):
        try:
            return operation()
        except management.SetupError as exc:
            if exc.code not in ('node_not_ready', 'ce_not_ready'):
                raise
        time.sleep(1)
    raise RuntimeError('CFN or CE did not register')


def prepare(dc, upstream, port, internal_port):
    def published(service, number):
        return run(*dc, 'port', service, str(number)).split(':')[-1]

    mgmt = 'http://127.0.0.1:' + published('ioc-scale-cf-mgmt-svc', 9000)
    grpc = 'host.docker.internal:' + published('ioc-scale-cfn-svc', 9003)
    audit = 'http://127.0.0.1:' + published('ioc-scale-cfn-svc', 9002)
    remote = f'http://host.docker.internal:{upstream}'
    data = dict(version=2, name='registration', runtime=dict(type='python'),
                fabric=dict(management_url=mgmt, enforcement_address=grpc, cfn_name='default-cfn'),
                mas=dict(mode='register'), agents=[dict(key=a) for a in ['one', 'two', 'three', 'denied']],
                proxy=dict(environment=dict(CF_ENFORCEMENT_ALLOW_PLAINTEXT='true', CF_ENFORCEMENT_TIMEOUT='6s')),
                providers=[dict(key='model', url=remote + '/v1', setting='OPENAI_BASE_URL')],
                mcp_servers=[dict(key='tools', url=remote + '/mcp')])
    Path('register.yaml').write_text(yaml.safe_dump(data))
    setup = Setup('register.yaml')
    until(lambda: management.bind_workspace(setup.config))
    identity = setup.run('register')
    assert identity == setup.run('register')
    members = json.loads((setup.config.state / 'registration.json').read_text())['ids']
    rules = []
    for a, b in [('one', 'two'), ('two', 'three'), ('three', 'tools'), ('one', 'model'), ('two', 'model'),
                 ('three', 'model'), ('denied', 'model'), ('one', 'three')]:
        effect = 'DENY' if (a, b) in [('denied', 'model'), ('one', 'three')] else 'ALLOW'
        rules.append(dict(id=a + '_' + b, effect=effect, sources=[members[a]], destinations=[members[b]],
                          reason='qualification'))
    Path('policy.json').write_text(json.dumps({'mas': [{'mas_id': identity['mas_id'], 'rules': rules}]}))
    Path('policy.json').chmod(0o644)
    run(*dc, 'up', '-d', 'ce')
    setup.config.data['ce'] = dict(mode='existing', address='ce:18001')
    until(lambda: management.associate(setup.config, health_check=lambda ce: None))
    data['mas'] = dict(mode='existing', id=identity['mas_id'])
    for group in ['agents', 'providers', 'mcp_servers']:
        for member in data[group]:
            member['id'] = members[member['key']]
    data['name'] = 'pythonproof'
    data['runtime'].update(port=port, internal_port=internal_port)
    return data, members, audit

def verify(audit, mas_id, members, server, output, mode="host", source_traces=None, model_calls=None):
    traces = set(re.findall(r'(?:TRACE|Trace) ([a-f0-9]{32})', output))
    assert traces, 'missing application trace'
    if model_calls:
        assert len(traces) == 1
        expected = Counter((name, 'model') for name in model_calls)
    elif mode == 'radar':
        expected = Counter({(name, 'model'): 3 for name in ('one', 'two', 'three')})
    elif mode == 'blocked':
        expected = Counter([('denied', 'model')])
    elif mode == 'mixed':
        expected = Counter([('one', 'two'), ('two', 'three'), ('three', 'model')])
    else:
        expected = Counter([('one', 'two'), ('two', 'three'), ('one', 'three'), ('three', 'tools'),
                            ('one', 'model'), ('denied', 'model')])
    count = sum(expected.values())
    for _ in range(60):
        with urlopen(audit + '/api/internal/mgmt/audit?page=0&pageSize=100', timeout=5) as response:
            rows = json.load(response)['data']
        selected = [r for r in rows if r['audit_information'].get('trace_id') in traces]
        if len(selected) >= count * 2:
            break
        time.sleep(.25)
    ids = {v: k for k, v in members.items()}
    by_span = {}
    for row in selected:
        r = row['audit_information']
        assert r['mas_id'] == mas_id
        span = r['trace_id'], r['span_id']
        group = by_span.setdefault(span, {})
        assert row['source'] not in group, ('duplicate', span)
        group[row['source']] = r
    assert len(by_span) == count
    edges = Counter()
    upstream = []
    for (tid, sid), records in by_span.items():
        cf, proxy = records['CFN'], records['PROXY']
        pair = ids[cf['source_agent_id']], ids[cf['destination_agent_id']]
        assert pair == (ids[proxy['source_agent_id']], ids[proxy['destination_agent_id']])
        if source_traces is not None:
            assert source_traces[pair[0]] == tid, ('wrong workload trace', pair)
        edges[pair] += 1
        deny = pair in [('one', 'three'), ('denied', 'model')]
        assert cf['ce_invoked'] and cf['outcome'] == ('DECISION_DENY' if deny else 'DECISION_ALLOW')
        assert proxy['returned_disposition'] == 'DISPOSITION_ACTION_' + ('BLOCK' if deny else 'ALLOW')
        assert proxy['applied_outcome'] == 'APPLIED_OUTCOME_' + ('BLOCKED' if deny else 'ALLOWED')
        assert proxy['upstream_invocation'] == 'UPSTREAM_INVOCATION_STATE_' + ('NOT_CALLED' if deny else 'COMPLETED')
        if not deny and pair[1] in ('tools', 'model'):
            upstream.append(('/mcp' if pair[1] == 'tools' else '/v1/chat/completions', sid))
    assert edges == expected, edges
    assert Counter(upstream) == Counter(server.calls), server.calls
    if model_calls:
        actual = {sid: ids[records['CFN']['source_agent_id']] for (_, sid), records in by_span.items()}
        assert [actual[sid] for _, sid in server.calls] == [k for k in model_calls if k != 'denied']
    server.calls.clear()
    if mode in ('radar', 'blocked'):
        spans = json.loads(output.split('SPANS ')[1].splitlines()[0])
        assert set(by_span) == {(tid, sid) for tid, sid, name in spans if name == 'openai.chat'}
    print('PASS', sorted(traces), count, 'decisions and matching proxy records', dict(edges), flush=True)


def lose_response(setup, module, matches):
    """Execute the real Docker command and discard only its successful response."""
    docker = module.docker

    def interrupted(config, *args):
        result = docker(config, *args)
        if matches(args):
            raise SetupError('injected lost Docker response', 'lost_response')
        return result

    with patch.object(module, 'docker', interrupted):
        try:
            setup.up()
        except SetupError as error:
            if error.code != 'lost_response':
                raise
        else:
            raise AssertionError('Docker fault injection did not run')


def qualify(python, mad, image, framework_python, profile=None, examples=False):
    project = 'iocproof' + secrets.token_hex(6)
    dc = ['docker', 'compose', '-p', project, '-f', 'compose.json']
    platform()
    with contextlib.ExitStack() as stack:
        server = ThreadingHTTPServer(('127.0.0.1', 0), Upstream)
        server.calls = []
        threading.Thread(target=server.serve_forever, daemon=True).start()
        stack.callback(server.server_close)
        stack.callback(server.shutdown)
        stack.callback(run, *dc, 'down', '--volumes')
        run(*dc, 'up', '-d', '--wait', 'ioc-scale-cfn-svc')
        with socket.socket() as first, socket.socket() as second:
            first.bind(('127.0.0.1', 0))
            second.bind(('127.0.0.1', 0))
            data, members, audit = prepare(dc, server.server_port, first.getsockname()[1], second.getsockname()[1])
        if examples:
            from example_proof import exercise
            exercise(SRC.parent / 'examples', data, members,
                     lambda output, calls: verify(audit, data['mas']['id'], members, server,
                                                  output, model_calls=calls))
            return
        if profile:
            from kube_proof import exercise
            exercise(profile, project, image, data, run,
                     lambda output, traces: verify(audit, data['mas']['id'], members, server,
                                                   output, source_traces=traces))
            return
        Path('python.yaml').write_text(yaml.safe_dump(data))
        local = Setup('python.yaml')
        stack.callback(local.down)
        lose_response(local, host_runtime, lambda args: args[0] == 'create')
        assert not (local.config.state / 'gateway.json').exists()
        manifest = local.up()['IOC_PYTHON_CLIENTS']
        print('PASS recovered lost docker create response', flush=True)
        assert manifest == local.up()['IOC_PYTHON_CLIENTS']
        report = local.doctor(live=True)
        assert report['ready'], report['checks']
        env = dict(os.environ, IOC_PYTHON_CLIENTS=manifest, PYTHONPATH=str(SRC), OBSERVE_METRICS_ENABLED='false')
        mas = data['mas']['id']
        print('Host Python', flush=True)
        verify(audit, mas, members, server, run(python, HERE / 'activity.py', env=env))
        if framework_python:
            print('LangGraph / LangChain / Python', flush=True)
            verify(audit, mas, members, server, run(framework_python, HERE / 'mixed.py', env=env), 'mixed')
        if mad:
            print('RADAR DebateRunner + Observe', flush=True)
            env['PYTHONPATH'] += os.pathsep + str(mad)
            verify(audit, mas, members, server, run(python, HERE / 'radar.py', env=env), 'radar')
            verify(audit, mas, members, server, run(python, HERE / 'radar.py', '--blocked', env=env), 'blocked')

        print('Compose', flush=True)
        app_project = project + 'app'
        data['name'] = 'containerproof'
        data['runtime'] = dict(type='docker-compose', project=app_project, file='app.yaml', internal_port=19445)
        services = {}
        for name in ('shared', 'worker'):
            services[name] = dict(image=image, pull_policy='never', command=['python3', '/activity.py'],
                                  environment=dict(PROOF_ROLE=name, PYTHONPATH='/cli'),
                                  volumes=[f'{SRC}:/cli:ro', f'{HERE}/activity.py:/activity.py:ro'],
                                  healthcheck=dict(test=['CMD', 'test', '-f', '/tmp/ready'], interval='2s', retries=10))
        data['workloads'] = [dict(name=name, service=name) for name in services]
        for a in data['agents']:
            a['workload'] = 'worker' if a['key'] == 'denied' else 'shared'
        Path('app.yaml').write_text(yaml.safe_dump(dict(services=services)))
        Path('container.yaml').write_text(yaml.safe_dump(data))
        app = Setup('container.yaml')
        try:
            lose_response(app, workloads, lambda args: args[0] == 'compose' and '--wait' in args and 'worker' in args)
            receipt = app.config.state / 'workloads.json'
            before = json.loads(receipt.read_text())['ids']
            assert len(before) == 4 and set(services) <= before.keys()
            assert app.up()['phase'] == 'Running'
            assert app.up()['phase'] == 'Running'
            assert json.loads(receipt.read_text())['ids'] == before
            print('PASS recovered Compose wait with all four original IDs', flush=True)
            report = app.doctor(live=True)
            assert report['ready'], report['checks']
            output = run('docker', 'compose', '-p', app_project, '-f', 'app.yaml', 'logs', '--no-log-prefix')
            verify(audit, mas, members, server, output)
        finally:
            if (app.config.state / 'workloads.json').exists():
                app.down()
                run('docker', 'network', 'rm', app_project + '_default')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--mad', type=Path, help='ce-radar/mad_attack_env checkout with its observability venv')
    parser.add_argument('--examples', action='store_true', help='only test quickstarts via the installed CLI')
    parser.add_argument('--image', help='local Python 3 image with opentelemetry-sdk')
    parser.add_argument('--framework-python', type=Path, help='Python with LangGraph, langchain-openai and OTel SDK')
    parser.add_argument('--minikube-profile', help='run only the live Kubernetes proof on this disposable cluster')
    args = parser.parse_args()
    if args.examples and (args.minikube_profile or args.mad or args.framework_python or args.image):
        parser.error('run --examples separately')
    if not args.examples and not args.image:
        parser.error('--image is required for the container scenarios')
    if args.minikube_profile and (args.mad or args.framework_python):
        parser.error('Minikube runs separately from the host and Compose scenarios')
    framework_python = args.framework_python.absolute() if args.framework_python else None
    if not __debug__ or os.environ.get('PYTHONOPTIMIZE'):
        raise RuntimeError('qualification requires assertions')
    mad = args.mad.resolve() if args.mad else None
    python = mad / '.venv/bin/python' if mad else sys.executable
    for key in list(os.environ):
        if key.startswith(('IOC_', 'IOA_', 'IOCCE_', 'OPENAI_', 'OBSERVE_', 'OTEL_', 'CFN_', 'COMPOSE_')):
            os.environ.pop(key)
    os.umask(0o077)
    with tempfile.TemporaryDirectory() as directory, contextlib.chdir(directory):
        qualify(python, mad, args.image, framework_python, args.minikube_profile, args.examples)
