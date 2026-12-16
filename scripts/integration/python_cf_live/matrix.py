# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Run independent acceptance profiles. Publish evidence only after successful teardown."""
import argparse
import contextlib
import json
import os
from pathlib import Path
import secrets
import sys
import tempfile
from unittest.mock import patch

import yaml

from run import HERE, Setup, qualify, run, verify
from ioc_proxy_cli.runtime import agent, post_json


def compact(data, members, server, audit):
    from live import filesystem
    fabric = data['fabric']
    mas = data['mas']['id']
    env = dict(IOC_CF_MANAGEMENT_URL=fabric['management_url'], IOC_CFN_NAME=fabric['cfn_name'],
               IOC_CF_ENFORCEMENT_ADDRESS=fabric['enforcement_address'],
               OPENAI_BASE_URL=data['providers'][0]['url'], MCP_SERVER_URL=data['mcp_servers'][0]['url'])
    source = dict(version=2, name='registration', runtime=data['runtime'], proxy=data['proxy'],
                  agents=[a['key'] for a in data['agents']])
    with tempfile.TemporaryDirectory() as directory, contextlib.chdir(directory), patch.dict(os.environ, env):
        Path('ioc.yaml').write_text(yaml.safe_dump(source))
        app = Setup('ioc.yaml')
        assert app.plan()['steps'] == ['resolve', 'start-local-gateway']
        assert not app.config.state.exists()
        try:
            gateway = app.up()
            assert app.up() == gateway
            assert app.identity()['mas_id'] == mas and app.doctor(live=True)['ready']
            manifest = gateway['IOC_PYTHON_CLIENTS']
            run(sys.executable, HERE / 'isolation.py', env=dict(os.environ, IOC_PYTHON_CLIENTS=manifest))
            output = filesystem(server, manifest)
            tools = verify(audit, mas, members, server, output, 'filesystem')
            output = run(sys.executable, HERE / 'mixed.py',
                         env=dict(os.environ, IOC_PYTHON_CLIENTS=manifest, MODEL_NAME=server.model))
            mixed = verify(audit, mas, members, server, output, 'mixed')
        finally:
            if (app.config.state / 'installation.json').exists():
                app.down()
        assert app.status()['phase'] == 'Stopped' and not Path(manifest).exists()
        return {'compact': [tools, mixed]}


def stress(app, dc, data, members, server, audit, env):
    results = {}
    mas = data['mas']['id']
    for size in (10, 50, 100):
        calls = json.loads(run(sys.executable, HERE / 'isolation.py', str(size), env=env))
        batch = {(tid, sid): key for tid, sid, key in calls}
        assert len(batch) == size
        output = '\n'.join('TRACE ' + tid for tid, _ in batch)
        results[f'batch-{size}'] = [verify(audit, mas, members, server, output, batch=batch)]
    service = 'ioc-scale-cfn-svc'
    run(*dc, 'pause', service)
    try:
        with patch.dict(os.environ, IOC_PYTHON_CLIENTS=env['IOC_PYTHON_CLIENTS']), agent('one'):
            status, _ = post_json('OPENAI_BASE_URL', {'model': 'demo', 'messages': [{'role': 'user', 'content': 'test'}]},
                                  traceparent=f'00-{secrets.token_hex(16)}-{secrets.token_hex(8)}-01')
            assert status in (403, 500, 502, 503, 504) and not server.calls, status
    finally:
        run(*dc, 'unpause', service)
    app.down()
    assert not Path(env['IOC_PYTHON_CLIENTS']).exists()
    manifest = app.up()['IOC_PYTHON_CLIENTS']
    assert manifest == app.up()['IOC_PYTHON_CLIENTS']
    output = run(sys.executable, HERE / 'activity.py', env=dict(env, IOC_PYTHON_CLIENTS=manifest))
    results['recovery'] = [verify(audit, mas, members, server, output)]
    return results


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('profile', choices=['examples', 'workloads', 'kubernetes', 'openshell', 'report'])
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--model-port', type=int)
    parser.add_argument('--model')
    parser.add_argument('--image')
    parser.add_argument('--mad', type=Path)
    parser.add_argument('--minikube-profile')
    args = parser.parse_args()
    if not __debug__ or os.getenv('PYTHONOPTIMIZE'):
        parser.error('assertions must be enabled')
    if args.profile == 'report':
        from report import render
        return render(args.output)
    if args.profile == 'workloads' and not (args.image and args.mad):
        parser.error('workloads requires --image and --mad')
    if args.profile == 'kubernetes' and not (args.image and args.minikube_profile):
        parser.error('kubernetes requires --image and --minikube-profile')
    if args.minikube_profile and args.profile != 'kubernetes':
        parser.error('only the kubernetes profile accepts a Minikube target')
    if args.profile == 'examples' and not (args.model and args.model_port):
        parser.error('examples requires --model and --model-port for a local provider')
    for key in list(os.environ):
        if key.startswith(('IOC_', 'IOA_', 'IOCCE_', 'OPENAI_', 'OBSERVE_', 'OTEL_', 'CFN_', 'COMPOSE_',
                           'LANGCHAIN_', 'LANGSMITH_', 'MCP_SERVER_', 'AI_GATEWAY_')):
            os.environ.pop(key)
    os.umask(0o077)
    output = args.output.resolve()
    output.mkdir(exist_ok=True, parents=True)
    from report import invalidate
    invalidate(output)
    target = output / (args.profile + '.json')
    target.unlink(missing_ok=True)
    mad = args.mad.resolve() if args.mad else None
    with tempfile.TemporaryDirectory() as directory, contextlib.chdir(directory):
        if args.profile == 'openshell':
            from native import exercise
            # Compose labels and the CLI must use the same canonical path on macOS.
            results = exercise(Path(directory).resolve())
        else:
            results = qualify(mad / '.venv/bin/python' if mad else sys.executable,
                              mad, args.image, sys.executable, args.minikube_profile,
                              examples=args.profile == 'examples', matrix=True,
                              live=(args.model_port, args.model) if args.profile == 'examples' else None)
    target.write_text(json.dumps(results, indent=2) + '\n')
    print('Verified', args.profile, target)


if __name__ == '__main__':
    main()
