# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Owner-scoped container deployments of the cooperative Python gateway."""
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil

from . import operations
from .config import document
from .errors import SetupError
from .local import COOPERATIVE, LABEL, docker, gateway_environment, gateway_input, install_assets, preview
from .management import _identity, register
from .state import locked, save

MOUNT = '/run/ioc-python'
CLIENTS = 'IOC_PYTHON_CLIENTS'


def validate_mounts(config, services):
    # A second bind of the project root would expose every sibling gateway's keys.
    private = config.state.parent.resolve()
    for service in services.values():
        for mount in service.get('volumes', []):
            if mount.get('type') == 'bind':
                source = Path(mount['source']).resolve()
                if private.is_relative_to(source) or source.is_relative_to(private):
                    raise SetupError('Compose bind mount exposes .ioc-proxy-cli. Mount only application '
                                     'files or place the onboarding YAML outside the mounted tree.')


def compose_override(config, identity, owner, directory, services):
    validate_mounts(config, services)
    proxy = config.data['proxy']
    result = {}
    for key, row in proxy['target']['workloads'].items():
        name = row['service']
        base = services.get(name)
        gateway = 'ioc-gw-' + hashlib.sha256((owner + key).encode()).hexdigest()[:16]
        if base is None or gateway in services or base.get('network_mode') or base.get('profiles'):
            raise SetupError('select an enabled Compose service on a standard network')
        if (CLIENTS in base.get('environment', {}) or LABEL in base.get('labels', {})
                or any(m.get('target') == MOUNT for m in base.get('volumes', []))
                or base.get('deploy', {}).get('replicas', 1) != 1 or base.get('scale', 1) != 1):
            raise SetupError('conflicting Python integration or unsupported service replicas')
        if directory is None:
            result[name] = result[gateway] = None
            continue
        networks = list(base.get('networks') or {'default': {}})
        inputs = gateway_input(config, identity, row)
        inputs['GatewayHost'] = gateway
        folder = directory / gateway
        folder.mkdir(mode=0o700, exist_ok=True)
        save(folder / 'input.json', inputs)
        bind = {'type': 'bind', 'source': str(folder).replace('$', '$$'), 'bind': {'create_host_path': False}}
        result[gateway] = {
            'image': proxy['image'], 'pull_policy': 'never' if proxy['images'] == 'local' else 'always',
            'user': f'{os.getuid()}:{os.getgid()}', 'networks': networks, 'labels': {LABEL: owner},
            'read_only': True, 'tmpfs': ['/tmp:rw,mode=1777'], 'cap_drop': ['ALL'],
            'security_opt': ['no-new-privileges:true'], 'extra_hosts': ['host.docker.internal:host-gateway'],
            'environment': gateway_environment(config), 'entrypoint': list(COOPERATIVE),
            'volumes': [dict(bind, target='/exchange'),
                        dict(bind, source=str(directory / 'assets').replace('$', '$$'),
                             target='/etc/sidecar', read_only=True)],
            'healthcheck': {'test': ['CMD', *COOPERATIVE, '--ready'],
                            'interval': '2s', 'timeout': '2s', 'retries': 15}}
        result[name] = {'environment': {CLIENTS: MOUNT + '/clients.json'}, 'labels': {LABEL: owner},
                        'volumes': [dict(bind, target=MOUNT, read_only=True)],
                        'depends_on': {gateway: {'condition': 'service_healthy'}}}
    return {'services': result}


def containers(config, target, receipt, *, creating=()):
    # Only accept previously unseen IDs while collecting the result of our own create.
    result = {}
    for service in receipt['services']:
        ids = docker(config, 'ps', '-aq', '--no-trunc', '--filter',
                     'label=com.docker.compose.project=' + target['project'], '--filter',
                     'label=com.docker.compose.service=' + service)
        if not ids:
            continue
        if not re.fullmatch('[0-9a-f]{64}', ids):
            raise SetupError('expected a single owned container per service')
        info = json.loads(docker(config, 'inspect', '--format', '{{json .}}', ids))
        labels = info['Config']['Labels']
        state = info.get('State', {})
        expected = receipt.get('ids', {}).get(service)
        new = expected is None and service in creating and state.get('Status') == 'created'
        if (not state or labels.get(LABEL) != receipt['owner'] or labels.get('com.docker.compose.service') != service
                or labels.get('com.docker.compose.project') != target['project']
                or (expected != ids and not new)):
            raise SetupError('existing or replaced Compose container, refusing adoption')
        healthy = state.get('Health', {}).get('Status') == 'healthy'
        ready = state['Running'] and (healthy if 'Health' in state or service.startswith('ioc-gw-') else True)
        result[service] = (ids, ready)
    return result


def compose(config, action, receipt, path, identity, services):
    target = config.data['proxy']['target']
    owner = receipt['owner']
    directory = config.state / ('compose-' + owner)
    override = directory / 'override.json'
    engine = operations.docker_engine_id(config)
    if receipt.setdefault('engine', engine) != engine:
        raise SetupError('Docker engine differs from the installation receipt')
    base = ['compose', '-p', target['project'], '-f', str(config.resolve(target['file']))]
    args = base + ['-f', str(override)]
    if action == 'up' and 'services' not in receipt:
        directory.mkdir(mode=0o700)
        try:
            spec = compose_override(config, identity, owner, directory, services)
            receipt['services'] = sorted(spec['services'])
            containers(config, target, receipt)
            install_assets(config, directory / 'assets')
            save(override, spec)
            receipt['override_hash'] = hashlib.sha256(override.read_bytes()).hexdigest()
            docker(config, *args, 'config', '--quiet')
            save(path, receipt)
        except Exception:
            shutil.rmtree(directory)
            raise
    current = containers(config, target, receipt)
    apps = [row['service'] for row in target['workloads'].values()]
    gateways = sorted(set(receipt['services']) - set(apps))
    if action == 'down':
        for name in apps + gateways:
            if name in current:
                docker(config, 'rm', '-f', current[name][0])
        if directory.exists():
            shutil.rmtree(directory)
        path.unlink()
        return {'phase': 'Stopped'}
    if action == 'up':
        if set(receipt.get('ids', {})) - current.keys():
            raise SetupError('owned Compose container missing. Run down before recreating the installation')
        if hashlib.sha256(override.read_bytes()).hexdigest() != receipt['override_hash']:
            raise SetupError('generated Compose override changed')
        for group in (gateways, apps):
            if all(current.get(name, (None, False))[1] for name in group):
                continue
            command = [*args, 'up', '--no-build', '--no-deps', '--no-recreate']
            missing = set(group) - current.keys()
            if missing:
                # Pin the IDs before waiting for health, even on a partial create.
                try:
                    docker(config, *command, '--no-start', *group)
                finally:
                    current = containers(config, target, receipt, creating=missing)
                    receipt.setdefault('ids', {}).update({name: info[0] for name, info in current.items()})
                    save(path, receipt)
                if not set(group).issubset(current):
                    raise SetupError('Compose did not create all selected containers')
            docker(config, *command, '-d', '--wait', '--wait-timeout', '45', *group)
            current = containers(config, target, receipt)
            if not all(name in current and current[name][1] for name in group):
                raise SetupError('Compose services failed to start')
    ready = {name: current.get(name, (None, False))[1] for name in receipt['services']}
    return {'phase': 'Running' if all(ready.values()) else 'Unavailable',
            'services': ready, 'override': str(override), 'enforcement_verified': False}


def kubernetes(config, action, receipt, path, identity):
    proxy = config.data['proxy']
    target = proxy['target']
    namespace = target['namespace']
    cmd = ['kubectl', '--context', target['context'], '--namespace', namespace]
    patches = {}
    ready = {}
    for key, row in target['workloads'].items():
        resource = 'deployment/' + row['deployment']
        dep = json.loads(operations.execute(cmd + ['get', resource, '-o', 'json']))
        uid = receipt.setdefault('uids', {}).setdefault(key, dep['metadata']['uid'])
        request = {'Deployment': dep, 'Reference': row['ref'], 'Container': row['container'],
                   'UID': uid, 'RunAs': row['uid'], 'Owner': receipt['owner'], 'Image': proxy['image'],
                   'SidecarImage': proxy['sidecar_image'], 'WasmImage': proxy['wasm_image'],
                   'Pull': 'Never' if proxy['images'] == 'local' else 'Always',
                   'Environment': gateway_environment(config), 'Input': gateway_input(config, identity, row),
                   'Remove': action == 'down'}
        patch = json.loads(operations.execute(['ioc-operator', '--platform=kubernetes-python'],
                                              input=json.dumps(request, sort_keys=True, separators=(',', ':'))))
        if patch:
            patches[resource] = patch
        status = dep.get('status', {})
        replicas = dep['spec'].get('replicas', 1)
        ready[key] = (not patch and replicas > 0
                      and status.get('observedGeneration') == dep['metadata']['generation']
                      and status.get('updatedReplicas') == replicas == status.get('availableReplicas')
                      and status.get('replicas') == replicas)
    if action != 'status':
        if action == 'up':
            save(path, receipt)
        for resource, patch in patches.items():
            operations.execute(cmd + ['patch', resource, '--type=strategic', '--patch-file=/dev/stdin'],
                               input=json.dumps(patch))
        if action == 'down':
            path.unlink()
            return {'phase': 'RemovalSubmitted', 'changed': sorted(patches)}
    return {'phase': 'Running' if all(ready.values()) else 'Pending', 'ready': ready,
            'changed': sorted(patches) if action == 'up' else [], 'enforcement_verified': False}


def lifecycle(setup, action, **options):
    config = setup.config
    target = config.data['proxy']['target']
    if action not in ('up', 'status', 'down', 'register'):
        raise SetupError('container workloads support up, status, down and register')
    if action != 'status':
        preview(config, action)
    path = config.state / 'workloads.json'
    if action == 'status' and not path.exists():
        return {'phase': 'Stopped'}
    with locked(config.state / 'lifecycle'):
        setup._ownership(action, record=action == 'register')
        if action == 'register':
            return register(config, recover_id=options.get('recover_mas_id'))
        if not path.exists() and action != 'up':
            return {'phase': 'Stopped'}
        receipt = document(path) if path.exists() else {'owner': secrets.token_hex(16)}
        if not re.fullmatch('[a-f0-9]{32}', receipt.get('owner', '')):
            raise SetupError('invalid workload receipt')
        services = None
        if action == 'up':
            # Validate placement before persisting ownership or creating remote identities.
            if target['type'] == 'docker-compose':
                services = json.loads(docker(config, 'compose', '-p', target['project'], '-f',
                                             str(config.resolve(target['file'])), 'config', '--format', 'json'))['services']
                names = compose_override(config, None, receipt['owner'], None, services)
                if not path.exists():
                    containers(config, target, dict(receipt, services=sorted(names)))
            elif not path.exists():
                if config.data['mas']['mode'] == 'register':
                    manifest = config.inline_members
                    ids = {m['key']: secrets.token_hex(16) for group in ('agents', 'providers', 'mcp_servers')
                           for m in manifest.get(group, [])}
                    provisional = _identity(manifest, ids, 'pending')
                else:
                    provisional = setup.identity()
                kubernetes(config, 'status', receipt, path, provisional)
            setup._ownership(action)
            if config.data['mas']['mode'] == 'register' and not path.exists():
                register(config, recover_id=options.get('recover_mas_id'))
        identity = setup.identity()
        fingerprint = hashlib.sha256(json.dumps([config.data, identity, config.inline_environment],
                                                sort_keys=True).encode()).hexdigest()
        if receipt.setdefault('fingerprint', fingerprint) != fingerprint:
            raise SetupError('restore the installed workload inputs before running down')
        if target['type'] == 'docker-compose':
            return compose(config, action, receipt, path, identity, services)
        return kubernetes(config, action, receipt, path, identity)
