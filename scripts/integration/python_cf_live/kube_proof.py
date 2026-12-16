# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Live verification on a disposable, explicitly named Minikube profile."""
import json
import os
from pathlib import Path
import re
import subprocess

import yaml

from ioc_proxy_cli.api import Setup


def deployment(name, image, namespace):
    labels = {'app': name}
    cmd = ('if [ -n "${IOC_PYTHON_CLIENTS:-}" ]; then exec python3 /proof/activity.py; '
           'else touch /tmp/ready; exec sleep 600; fi')
    app = dict(name='app', image=image, imagePullPolicy='Never', command=['sh', '-ec', cmd],
               env=[dict(name='PROOF_ROLE', value=name), dict(name='PYTHONDONTWRITEBYTECODE', value='1')],
               securityContext=dict(runAsUser=1001, runAsNonRoot=True, allowPrivilegeEscalation=False,
                                    capabilities=dict(drop=['ALL'])),
               resources=dict(requests=dict(cpu='20m', memory='48Mi'), limits=dict(cpu='1', memory='256Mi')),
               readinessProbe={'exec': dict(command=['test', '-f', '/tmp/ready']), 'periodSeconds': 2})
    pod = dict(automountServiceAccountToken=False, terminationGracePeriodSeconds=5, containers=[app])
    template = dict(metadata=dict(labels=labels), spec=pod)
    return dict(apiVersion='apps/v1', kind='Deployment', metadata=dict(name=name, namespace=namespace),
                spec=dict(replicas=1, selector=dict(matchLabels=labels), template=template))


def exercise(profile, namespace, image, data, run, verify, *, matrix=False):
    if not re.fullmatch(r'ioc-kpy-[a-z0-9]+', profile) or not os.environ.get('KUBECONFIG'):
        raise ValueError('Use a temporary ioc-kpy- profile with a separate KUBECONFIG')
    base = ['kubectl', '--context', profile]
    if run('kubectl', 'config', 'get-contexts', '-o', 'name') != profile:
        raise ValueError('The test kubeconfig must contain only the test context')
    nodes = json.loads(run(*base, 'get', 'nodes', '-o', 'json'))['items']
    if len(nodes) != 1 or nodes[0]['metadata']['name'] != profile:
        raise ValueError('Expected a single-node test cluster')
    cmd = base + ['-n', namespace]
    names = ('shared', 'worker')
    targets = sorted('deployment/' + name for name in names)

    def snapshot():
        result = {}
        for target in targets:
            run(*cmd, 'rollout', 'status', target, '--timeout=75s')
            dep = json.loads(run(*cmd, 'get', target, '-o', 'json'))
            result[target] = (dep['metadata']['uid'], dep['spec']['template'])
        return result

    data['name'] = 'kubeproof'
    data['runtime'] = dict(type='kubernetes', context=profile, namespace=namespace, internal_port=19445)
    data['workloads'] = [dict(name=name, deployment=name, container='app', uid=1001) for name in names]
    for agent in data['agents']:
        agent['workload'] = 'worker' if agent['key'] == 'denied' else 'shared'
    Path('ioc.yaml').write_text(yaml.safe_dump(data))
    app = Setup('ioc.yaml')
    assert app.plan() == app.up(dry_run=True)
    apps = [deployment(name, image, namespace) for name in names]
    if matrix:
        for item in apps:
            item['spec']['template']['spec']['containers'][0]['env'].append(dict(name='PROOF_ISOLATION', value='1'))
    Path('apps.yaml').write_text(yaml.safe_dump_all(apps))
    run(*base, 'create', 'namespace', namespace)
    try:
        print('Minikube', profile, namespace, flush=True)
        run(*cmd, 'apply', '--dry-run=server', '-f', 'apps.yaml')
        run(*cmd, 'apply', '-f', 'apps.yaml')
        original = snapshot()
        print('Applying Python onboarding', flush=True)
        assert app.up()['changed'] == targets
        installed = snapshot()
        assert app.status()['phase'] == 'Running'
        report = app.doctor(live=True)
        assert report['ready'] and not report['enforcement_verified'], report['checks']
        print('PASS live diagnostics on both Deployments', flush=True)
        repeat = app.up()
        assert repeat['phase'] == 'Running' and repeat['changed'] == []
        assert snapshot() == installed
        output = []
        traces = {}
        for name in names:
            # Old pods may still be terminating after rollout status returns.
            pods = json.loads(run(*cmd, 'get', 'pods', '-l', 'app=' + name, '-o', 'json'))['items']
            pod, = [p for p in pods if not p['metadata'].get('deletionTimestamp')]
            target = 'pod/' + pod['metadata']['name']
            status = pod['status']
            containers = status['containerStatuses'] + status['initContainerStatuses']
            assert {c['name'] for c in containers} == {
                'app', 'ioc-python-plugins', 'ioc-python-wasm', 'ioc-envoy'}
            assert all(c['ready'] and c['restartCount'] == 0 for c in containers)
            print('Ready', target, 'without restarts', flush=True)
            clients = json.loads(run(*cmd, 'exec', target, '-c', 'app', '--', 'cat',
                                     '/run/ioc-python/clients.json'))
            expected = {a['key']: a['id'] for a in data['agents'] if a['workload'] == name}
            assert clients['agents'] == expected and clients['mas'] == data['mas']['id']
            logs = run(*cmd, 'logs', target, '-c', 'app')
            tid, = re.findall(r'TRACE ([0-9a-f]{32})', logs)
            print('Trace', name, tid, flush=True)
            traces.update(dict.fromkeys(expected, tid))
            if matrix:
                assert 'ISOLATED' in logs
            output.append(logs)
        assert len(set(traces.values())) == len(names)
        verify('\n'.join(output), traces)
        assert app.down()['changed'] == targets
        assert snapshot() == original
        assert app.status()['phase'] == 'Stopped'
        print('PASS scoped identities, repeated up, removal and original Deployment templates', flush=True)
    except Exception:
        for args in (['get', 'pods'], ['get', 'events', '--field-selector=type=Warning']):
            subprocess.run(cmd + args, timeout=10)
        for name in names:
            for container in ('app', 'ioc-envoy'):
                subprocess.run(cmd + ['logs', '-l', 'app=' + name, '-c', container, '--tail=8'], timeout=10)
        raise
    finally:
        run(*base, 'delete', 'namespace', namespace, '--timeout=90s')
