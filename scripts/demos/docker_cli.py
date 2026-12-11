#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Demo-owned Docker inputs for the installed generic setup CLI."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'lib'))
from demo_cli import DemoCLIError, invoke, operation_lock, require_installed, write_private
from literal_dotenv import load


def _setup_directory(parent):
    previous = parent / 'ioc-proxy-cli'
    if previous.exists() or previous.is_symlink():
        raise ValueError('Previous CLI state exists for this Docker demo. Verify its ownership before '
                         'starting another installation.')
    return parent / 'ioc-proxy-cli'


def configuration(owner):
    owner = Path(owner).resolve()
    values = load([owner])
    root = Path(values['RUNTIME_STATE_DIRECTORY'])
    if not root.is_absolute():
        raise ValueError('Docker demo runtime state must be absolute')
    project = values['COMPOSE_PROJECT_NAME']
    directory = _setup_directory(root.parent)
    path = directory / 'setup.json'
    identity = Path(values['RUNTIME_IDENTITY_FILE'])
    identity = identity if identity.is_absolute() else owner.parent / identity
    data = {'schema_version': 1, 'name': project.replace('_', '-'),
            'adapter': values['RUNTIME_ADAPTER'], 'infra': 'docker-compose',
            'state_directory': str(directory / 'state'),
            'platform': {'mode': 'external', 'cf_address': values.get('CF_ENFORCEMENT_ADDRESS', '')},
            'mas': {'mode': 'existing', 'identity_file': str(identity.resolve())},
            'ce': {'mode': 'none'},
            'proxy': {'check_compatibility': True,
                      'native_environment_file': str(owner), 'native_state_directory': str(root.resolve()),
                      'env_file': str(owner), 'project': project,
                      'compose_files': values['COMPOSE_FILE'].split(values.get('COMPOSE_PATH_SEPARATOR', os.pathsep)),
                      'images': values.get('RUNTIME_IMAGES', 'local'),
                      'timeout': int(values.get('RUNTIME_WAIT_TIMEOUT') or values.get('DEMO_WAIT_TIMEOUT')
                                     or os.environ.get('RUNTIME_WAIT_TIMEOUT') or os.environ.get('DEMO_WAIT_TIMEOUT', '180'))}}
    if not path.is_file() or json.loads(path.read_text()) != data:
        write_private(path, data)
    return path


def runtime(owner, action, *, environment=None):
    require_installed()
    selected = {'up': 'proxy-up', 'down': 'proxy-down'}.get(action, action)
    if selected not in ('proxy-up', 'proxy-down', 'status', 'logs'):
        raise ValueError('unsupported Docker demo CLI action')
    return invoke(configuration(owner), selected, environment=environment)


def management(owner, action, *, bootstrap, compose_files, environment=None,
               management_url=None, cfn_name=None, manifest=None, recover_id=None,
               platform_files=None, platform_stages=None):
    """Invoke management with demo-supplied registration and native CE inputs."""
    require_installed()
    owner = Path(owner).resolve()
    values = load([owner])
    environment = dict(os.environ if environment is None else environment)
    env_files = [Path(path) for path in values.get('COMPOSE_ENV_FILES', '').split(',') if path]
    if owner not in env_files:
        env_files.append(owner)
    policy = load(env_files)
    referenced = set(policy)
    for filename in [*compose_files, *(platform_files or [])]:
        referenced.update(re.findall(r'\$\{([A-Za-z_][A-Za-z0-9_]*)', Path(filename).read_text()))
    for key in referenced:
        environment.pop(key, None)
    environment.update(policy)
    if action == 'ce-up':
        identity_directory = environment.get('DEMO_IDENTITY_DIRECTORY')
        inputs = [('policy', environment.get('DEMO_CE_CONFIG_FILE')),
                  ('MAS identity', str(Path(identity_directory) / 'mas-id') if identity_directory else None)]
        for label, filename in inputs:
            try:
                path = Path(filename) if filename else None
                if path is None or not path.is_file():
                    raise OSError('missing or non-regular input')
                with path.open('rb') as stream:
                    stream.read(1)
            except OSError:
                raise ValueError(f'Generated CE {label} must be a regular readable file before CE startup; '
                                 'regenerate the selected canonical CE inputs and retry') from None
    timeout = int(values.get('DEMO_WAIT_TIMEOUT', environment.get('DEMO_WAIT_TIMEOUT', '180')))
    directory = _setup_directory(Path(values['RUNTIME_STATE_DIRECTORY']).parent)
    state = directory / 'management'
    manifest_path = directory / 'registration.json'
    if manifest is not None:
        if not manifest_path.is_file() or json.loads(manifest_path.read_text()) != manifest:
            write_private(manifest_path, manifest)
    data = {'schema_version': 1, 'name': values['COMPOSE_PROJECT_NAME'].replace('_', '-'),
            'adapter': values['RUNTIME_ADAPTER'], 'infra': 'docker-compose', 'state_directory': str(state),
            'platform': {'mode': 'external',
                         'management_url': management_url or values.get('DEMO_MGMT_URL', 'http://127.0.0.1:9000'),
                         'cfn_name': cfn_name or policy.get('CFN_NAME', '')},
            'mas': {'mode': 'register' if manifest is not None else 'existing',
                    'identity_file': values['RUNTIME_IDENTITY_FILE'], 'registration_file': str(manifest_path)},
            'proxy': {'project': values['COMPOSE_PROJECT_NAME'],
                      'timeout': timeout},
            'ce': {'mode': 'custom', 'service': 'ioc-scale-cf-demo-ce',
                   'address': bootstrap['ce_address'], 'type': bootstrap['ce_type'],
                   'readiness_via_compose': True,
                   'compose_files': list(map(str, compose_files)),
                   'project_directory': str(Path(compose_files[0]).parent),
                   'env_files': list(map(str, env_files)), 'profiles': ['demo-ce']}}
    if platform_files is not None:
        data['platform'].update(mode='managed', compose_files=list(map(str, platform_files)),
            project_directory=str(Path(platform_files[0]).parent), env_files=list(map(str, env_files)),
            services=list(dict.fromkeys(service for stage in platform_stages for service in stage['services'])),
            stages=platform_stages, oxp_url=policy.get('DEMO_OXP_URL', 'http://127.0.0.1:8081'),
            restart_services=['ioc-scale-cfn-svc'],
            timeout=timeout)
    path = directory / 'management.json'
    if not path.is_file() or json.loads(path.read_text()) != data:
        write_private(path, data)
    options = ('--recover-mas-id', recover_id) if recover_id else ()
    return invoke(path, action, options=options, environment=environment)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('check', 'dispatch', 'up', 'down', 'status', 'logs'))
    parser.add_argument('--owner')
    parser.add_argument('--directory')
    parser.add_argument('--command', nargs=argparse.REMAINDER)
    args = parser.parse_args()
    try:
        if args.action == 'check':
            require_installed()
            return 0
        if args.action == 'dispatch':
            if not args.directory or not args.command:
                parser.error('dispatch requires --directory and --command')
            with operation_lock(args.directory):
                return subprocess.run(args.command, env=os.environ | {'IOC_DEMO_LOCK_PARENT': str(os.getpid())}).returncode
        if not args.owner:
            parser.error('--owner is required')
        print(json.dumps(runtime(args.owner, args.action)))
        return 0
    except (DemoCLIError, OSError, ValueError, KeyError) as error:
        code = getattr(error, 'code', 'demo_configuration')
        print(f'{code}: {error}', file=sys.stderr)
        return 2


if __name__ == '__main__':
    raise SystemExit(main())
