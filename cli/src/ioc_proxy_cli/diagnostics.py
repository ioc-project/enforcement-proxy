# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Read-only Python workload inventory and explicit gateway network checks."""
import hashlib
import json

from . import operations
from .config import document
from .errors import SetupError
from .local import COOPERATIVE, gateway_input, owned


def _pods(target, key, receipt):
    cmd = ['kubectl', '--context', target['context'], '--namespace', target['namespace']]
    resource = 'deployment/' + target['workloads'][key]['deployment']
    dep = json.loads(operations.execute(cmd + ['get', resource, '-o', 'json']))
    if dep['metadata']['uid'] != receipt['uids'][key]:
        raise SetupError('Deployment replaced during diagnostics')
    labels = dep['spec']['template']['metadata']['labels']
    selector = ','.join(f'{k}={v}' for k, v in sorted(labels.items()))
    pods = json.loads(operations.execute(cmd + ['get', 'pods', '-l', selector, '-o', 'json']))['items']
    selected = []
    for pod in pods:
        if pod['metadata'].get('deletionTimestamp') or pod['status'].get('phase') != 'Running':
            continue
        for sidecar in pod['spec'].get('initContainers', []):
            if sidecar['name'] == 'ioc-envoy' and any(
                    env['name'] == 'IOC_PYTHON_OWNER' and env.get('value') == receipt['owner']
                    for env in sidecar.get('env', [])):
                name = pod['metadata']['name']
                selected.append((name, cmd + ['exec', 'pod/' + name, '-c', sidecar['name'], '--']))
    if not selected or len(selected) != dep['spec'].get('replicas', 1):
        raise SetupError('wait for all owned gateway Pods to be running')
    return selected


def _commands(config, target, key, receipt):
    if target.get('type') == 'kubernetes':
        return _pods(target, key, receipt)
    if target:
        service = 'ioc-gw-' + hashlib.sha256((receipt['owner'] + key).encode()).hexdigest()[:16]
        container = receipt['ids'][service]
    else:
        container = owned(config, receipt)
    if not container:
        raise SetupError('owned gateway is unavailable')
    return [(key, ['docker', 'exec', container])]


def inspect(setup, report, live):
    config = setup.config
    proxy = config.data['proxy']
    target = proxy.get('target', {})
    rows = target.get('workloads', {'process': None})
    registered = config.data['mas']['mode'] == 'existing' or config.identity_path.is_file()
    identity = setup.identity() if registered else None
    coverage = {}
    for key, row in rows.items():
        agents = row['keys'] if row else proxy['agents']
        coverage[key] = (gateway_input(config, identity, row)['Agents'] if identity else dict.fromkeys(agents))
    report.update(runtime=target.get('type', 'python'), mode='live' if live else 'offline',
                  mas_id=identity['mas_id'] if identity else None, identities=coverage,
                  destinations=sorted(proxy['settings']), internal_calls='explicit' if 'internal_port' in proxy else 'off',
                  enforcement_verified=False)
    if not report['ready']:
        report['next'] = 'Resolve the failed prerequisites before running up.'
        return report
    if not live:
        report['next'] = 'Run up, then doctor --live. Null identities are pending lookup or registration.'
        return report
    report['note'] = 'Checks listeners and TCP from the gateway. Verify CF policy and audit with application calls.'
    state = setup.status()
    active = state['phase'] in ('Listening', 'Running')
    report['checks'].append(dict(name='gateway', ok=active, phase=state['phase']))
    if active and identity:
        receipt = document(config.state / ('workloads.json' if target else 'gateway.json'))
        for key, agents in coverage.items():
            for instance, cmd in _commands(config, target, key, receipt):
                probe = json.loads(operations.execute(cmd + [*COOPERATIVE, '--diagnose'], timeout=20))
                match = probe['mas'] == identity['mas_id'] and probe['agents'] == agents
                checks = {'identity': match, 'listeners': probe['listeners']}
                for dest in ['cf', *report['destinations']]:
                    checks['tcp.' + dest] = probe['tcp'].get(dest, False)
                report['checks'].extend(dict(name=name, workload=key, instance=instance, ok=ok is True)
                                        for name, ok in checks.items())
    report['ready'] = bool(identity) and all(c['ok'] for c in report['checks'])
    report['next'] = ('Send allowed and denied calls and compare the CF and proxy audit records.' if report['ready']
                      else 'Check status, gateway logs and destination addresses from the gateway network.')
    return report
