# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Owner-scoped local gateway lifecycle. The application stays on the host."""
import hashlib
import json
import os
import re
import secrets
import shutil
import subprocess
import time
from urllib.parse import urlsplit

from . import operations
from .config import document
from .errors import SetupError
from .management import register, resolve
from .runtime import connection
from .state import locked, save

LABEL = 'io.ioc.python.owner'


ENTRYPOINT = '/etc/sidecar/plugins/ioc-proxy-entrypoint'
COOPERATIVE = (ENTRYPOINT, 'cooperative')


def install_assets(config, folder):
    """Run the existing installers once. Only the gateway mounts their output."""
    proxy = config.data['proxy']
    for subdir, image, files in (
        ('plugins', proxy['sidecar_image'], ['/ioc_sidecar_core.so', '/ioc-proxy-entrypoint']),
        ('wasm', proxy['wasm_image'], ['/ioc_traceparent.wasm']),
    ):
        dest = folder / subdir
        dest.mkdir(mode=0o700, parents=True)
        docker(config, 'run', '--rm', '--network=none', '--read-only', '--cap-drop=ALL',
               '--security-opt=no-new-privileges', '--user', f'{os.getuid()}:{os.getgid()}',
               '--pull', 'never' if proxy['images'] == 'local' else 'always',
               '--mount', f'type=bind,src={dest},dst=/out', '--entrypoint=/bin/cp', image, *files, '/out/')


def preview(config, action):
    if action not in ('up', 'down', 'register', 'proxy-up', 'proxy-down'):
        raise SetupError('unsupported Python lifecycle action')
    new = config.data['mas']['mode'] == 'register'
    if action == 'register' and not new or action == 'proxy-up' and new:
        raise SetupError('action incompatible with MAS mode')
    proxy = config.data['proxy']
    steps = ['register'] if new and action in ('up', 'register') else []
    if config.data['mas']['mode'] == 'resolve' and action in ('up', 'proxy-up'):
        steps.append('resolve')
    if action != 'register':
        steps.append('stop-owned-gateway' if action.endswith('down') else 'start-local-gateway')
    if 'target' in proxy:
        target = proxy['target']
        if target['type'] == 'docker-compose' and action == 'up' and not config.resolve(target['file']).is_file():
            raise SetupError('runtime.file is missing. Set it to the Compose file relative to the onboarding YAML')
        if action.startswith('proxy-'):
            raise SetupError('container workloads use up or down')
        return {'action': action, 'infra': target['type'], 'adapter': 'envoy', 'name': config.data['name'],
                'workloads': {key: row['keys'] for key, row in target['workloads'].items()},
                'destinations': sorted(proxy['settings']), 'mode': 'cooperative',
                'steps': (['register'] if new and action in ('register', 'up') else []) +
                         ([] if action == 'register' else
                          ['remove-owned-integration' if action == 'down' else 'integrate-workloads'])}
    return {'action': action, 'infra': 'python', 'adapter': 'envoy', 'name': config.data['name'],
            'agents': proxy['agents'], 'destinations': sorted(proxy['settings']),
            'listener': f"127.0.0.1:{proxy['port']}", 'steps': steps, 'mode': 'cooperative'}


def gateway_input(config, identity, workload=None):
    proxy = config.data['proxy']
    keys = workload['keys'] if workload else proxy['agents']
    matches = [w for w in identity['workloads'] if w['kind'] == 'agent'
               and (not workload or w['workload_ref'] == workload['ref'])]
    if len(matches) != 1:
        raise SetupError('registered workload differs from the application')
    member = matches[0]
    agents = member.get('agent_ids') or {keys[0]: member['agent_id']}
    if sorted(agents) != keys:
        raise SetupError('registered membership differs from the application')
    result = {'Name': config.data['name'], 'Port': proxy['port'], 'MAS': identity['mas_id'],
              'Agents': agents, 'Providers': identity.get('external_destinations', []),
              'Settings': proxy['settings']}
    if 'internal_port' in proxy:
        result['InternalPort'] = proxy['internal_port']
    if 'MCP_SERVER_URL' in proxy['settings']:
        result['MCPHost'] = urlsplit(proxy['settings']['MCP_SERVER_URL']).hostname
        result['MCPID'] = next(w['mcp_server_id'] for w in identity['workloads'] if w['kind'] == 'mcp_server')
    return result


def docker(config, *args):
    return operations.execute(['docker', *args], cwd=config.root, timeout=180, include_stderr=args[0] == 'logs').strip()


def _pending_create(config, receipt, cid):
    # The daemon can finish create after the CLI loses its response. Only
    # recover an unstarted container with the exact installation mounts.
    info = json.loads(docker(config, 'inspect', '--format', '{{json .}}', cid))
    owner = receipt['owner']
    directory = config.state / ('gateway-' + owner)
    spec = info['Config']
    binds = [(m['Destination'], m['Source'], m['RW']) for m in info['Mounts'] if m['Type'] == 'bind']
    return (info['Id'] == cid and info['Name'] == '/ioc-gw-' + owner
            and info['State']['Status'] == 'created' and spec['Labels'].get(LABEL) == owner
            and spec['Image'] == receipt.get('image') and spec['Entrypoint'] == [ENTRYPOINT]
            and spec['Cmd'] == ['cooperative']
            and sorted(binds) == [('/etc/sidecar', str(directory / 'assets'), False),
                                 ('/exchange', str(directory), True)])


def owned(config, receipt, *, recover=False):
    if not re.fullmatch('[a-f0-9]{32}', receipt.get('owner', '')):
        raise SetupError('invalid gateway receipt')
    if receipt['engine'] != operations.docker_engine_id(config):
        raise SetupError('Python gateway belongs to a different Docker engine')
    found = docker(config, 'ps', '-aq', '--no-trunc', '--filter', f"label={LABEL}={receipt['owner']}")
    if not found:
        return None
    if not re.fullmatch('[a-f0-9]{64}', found):
        raise SetupError('Docker ownership mismatch; expected one gateway')
    if recover and 'id' not in receipt and _pending_create(config, receipt, found):
        receipt['id'] = found
        save(config.state / 'gateway.json', receipt)
    if found != receipt.get('id'):
        raise SetupError('Docker ownership mismatch; refusing to manage the container')
    return found


def ready(path, port):
    try:
        data = document(path)
        if not data['agents'] or set(data['routes']) != set(data['agents']) or data['port'] != port:
            return False
        for key, routes in data['routes'].items():
            client, _ = connection(path, key, next(iter(routes)), 1)
            try:
                client.connect()
            finally:
                client.close()
        return True
    except (OSError, SetupError, ValueError, KeyError, TypeError, StopIteration):
        return False


def stop(config, receipt):
    container = owned(config, receipt, recover=True)
    if container:
        docker(config, 'rm', '-f', container)
    directory = config.state / ('gateway-' + receipt['owner'])
    if directory.exists():
        shutil.rmtree(directory)
    (config.state / 'gateway.json').unlink()


def gateway_environment(config):
    return {'CF_ENFORCEMENT_ADDRESS': config.data['platform']['cf_address'],
            'CF_ENFORCEMENT_ALLOW_PLAINTEXT': 'false', 'ENFORCEMENT_FAILURE_POSTURE': 'fail_closed',
            'MAX_MEDIATED_BODY_BYTES': '1048576', 'AUDIT_CAPTURE_MAX_BYTES': '65536',
            'AUDIT_REDACT_PATTERNS': '["(?i)token=[^& ]+", "(?i)bearer [^ ]+"]',
            **config.inline_environment}


def start(config, inputs, engine, fingerprint):
    proxy = config.data['proxy']
    port = str(proxy['port'])
    owner = secrets.token_hex(16)
    directory = config.state / ('gateway-' + owner)
    directory.mkdir(mode=0o700)
    save(directory / 'input.json', inputs)
    env = gateway_environment(config)
    args = ['create', '--name', 'ioc-gw-' + owner, '--label', LABEL + '=' + owner, '--user', f'{os.getuid()}:{os.getgid()}',
            '--pull', 'never' if proxy['images'] == 'local' else 'always',
            '--cap-drop=ALL', '--security-opt=no-new-privileges', '--read-only',
            '--entrypoint', ENTRYPOINT,
            '--mount', f'type=bind,src={directory}/assets,dst=/etc/sidecar,readonly',
            '--tmpfs', '/tmp:rw,mode=1777', '--add-host', 'host.docker.internal:host-gateway',
            '--mount', f'type=bind,src={directory},dst=/exchange', '-p', f'127.0.0.1:{port}:{port}']
    if 'internal_port' in proxy:
        internal = proxy['internal_port']
        args.extend(['-p', f'127.0.0.1:{internal}:{internal}'])
    for key, value in env.items():
        args.extend(['-e', key + '=' + value])
    receipt = {'owner': owner, 'engine': engine, 'fingerprint': fingerprint, 'port': proxy['port'],
               'image': proxy['image']}
    save(config.state / 'gateway.json', receipt)
    try:
        install_assets(config, directory / 'assets')
        cid = docker(config, *args, proxy['image'], COOPERATIVE[1])
        if not re.fullmatch('[a-f0-9]{64}', cid):
            raise SetupError('Docker create returned no valid container ID')
        receipt['id'] = cid
        save(config.state / 'gateway.json', receipt)
        docker(config, 'start', receipt['id'])
        for _ in range(80):
            if ready(directory / 'clients.json', proxy['port']):
                return receipt
            if docker(config, 'inspect', '--format', '{{.State.Running}}', receipt['id']) != 'true':
                break
            time.sleep(.25)
        raise SetupError('Python gateway did not become ready; check image, endpoints and Envoy configuration')
    except (Exception, KeyboardInterrupt):
        stop(config, receipt)
        raise


def lifecycle(setup, action, *, dry_run=False, **options):
    config = setup.config
    proxy = config.data['proxy']
    if action == 'plan' or dry_run:
        return preview(config, options.get('plan_action', 'up') if action == 'plan' else action)
    if action == 'doctor':
        return setup.doctor(live=options.get('live', False))
    if action == 'images':
        return {'envoy': proxy['image'], 'sidecar': proxy['sidecar_image'],
                'wasm': proxy['wasm_image'], 'mode': proxy['images']}
    if action == 'compatibility':
        if options.get('input_files'):
            raise SetupError('Python integration uses declared destinations only')
        return {**preview(config, 'up'), 'status': 'needs-verification', 'runtime_checked': False}
    if 'target' in proxy:
        from .workloads import lifecycle as deploy
        return deploy(setup, action, **options)
    if action not in ('run', 'status', 'logs'):
        preview(config, action)
    if action == 'run' and not proxy['command']:
        raise SetupError('run requires runtime.command')
    path = config.state / 'gateway.json'
    if action == 'status' and not path.exists():
        return {'phase': 'Stopped'}
    with locked(config.state / 'lifecycle'):
        lookup = config.data['mas']['mode'] == 'resolve' and action in ('up', 'proxy-up')
        setup._ownership(action, record=not lookup and action in ('up', 'proxy-up', 'register'))
        receipt = document(path) if path.exists() else None
        if action in ('down', 'proxy-down'):
            if receipt:
                stop(config, receipt)
            return {'phase': 'Stopped'}
        if action == 'logs':
            tail = options.get('tail', 100)
            if (options.get('component', 'proxy') != 'proxy' or options.get('service')
                    or type(tail) is not int or not 1 <= tail <= 10000):
                raise SetupError('select Python proxy logs with a tail between 1 and 10000')
            if not receipt or not owned(config, receipt):
                raise SetupError('no owned Python gateway')
            return docker(config, 'logs', '--tail', str(tail), receipt['id'])
        if action == 'register':
            return register(config, recover_id=options.get('recover_mas_id'))
        fingerprint = hashlib.sha256(json.dumps([config.data, config.inline_members, config.inline_environment],
                                                sort_keys=True).encode()).hexdigest()
        if receipt and receipt['fingerprint'] != fingerprint:
            raise SetupError('gateway inputs changed; run down before replacing the gateway')
        if lookup:
            if options.get('recover_mas_id'):
                raise SetupError('recovery requires explicit registration')
            if (config.state / 'installation.json').exists() and not config.identity_path.is_file():
                raise SetupError('missing pinned identities; recover the original installation')
            # A failed first lookup must leave the user free to supply explicit IDs.
            resolve(config)
            setup._ownership(action, record=True)
        if receipt and action in ('up', 'proxy-up') and 'id' not in receipt:
            stop(config, receipt)
            receipt = None
        if receipt:
            manifest = config.state / ('gateway-' + receipt['owner']) / 'clients.json'
            if not owned(config, receipt) or not ready(manifest, receipt['port']):
                if action == 'status':
                    return {'phase': 'Unavailable'}
                raise SetupError('gateway unavailable; run down and up')
        elif action in ('up', 'proxy-up'):
            engine = operations.docker_engine_id(config)
            identity = (register(config, recover_id=options.get('recover_mas_id'))
                        if config.data['mas']['mode'] == 'register' else setup.identity())
            receipt = start(config, gateway_input(config, identity), engine, fingerprint)
            manifest = config.state / ('gateway-' + receipt['owner']) / 'clients.json'
        else:
            raise SetupError('start the Python gateway first')
        if action != 'run':
            return {'phase': 'Listening', 'mode': 'cooperative', 'IOC_PYTHON_CLIENTS': str(manifest),
                    'agents': proxy['agents'], 'enforcement_verified': False}
    env = dict(os.environ, IOC_PYTHON_CLIENTS=str(manifest))
    env.pop('IOC_PROXY_CLI_TOKEN', None)
    env.pop(config.data['platform'].get('token_env', 'IOC_PROXY_CLI_TOKEN'), None)
    return subprocess.run(proxy['command'], cwd=config.root, env=env, check=False).returncode
