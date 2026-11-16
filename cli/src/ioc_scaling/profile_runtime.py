# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Build an installation view from package-owned setup and app-owned native assets.

The view contains no second copy of application source. It gives extracted native
runners stable paths while keeping their mutable state in the original app scope.
Only this module knows the legacy source-tree layout of the NOA integration.
"""
from pathlib import Path
import os
import shlex
import shutil
import sys

from .errors import SetupError
from .operations import environment, execute, literal_env
from .resources import ASSETS, materialize_noa_platform
from .state import write_private


def _link(target, source):
    source = Path(source).absolute()
    if target.is_symlink():
        if target.readlink() == source:
            return
        target.unlink()
    elif target.exists():
        raise SetupError('profile view conflicts with an existing owned path')
    target.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    target.symlink_to(source, target_is_directory=source.is_dir())


def materialize(setup, target, *, readonly=False):
    target = Path(target)
    target.mkdir(parents=True, exist_ok=True, mode=0o700)
    # Older views linked the entire app-owned OpenShell directory. Replace only
    # that known link before copying package setup, never write through to source.
    legacy = target / 'demos/docker-compose/noa/openshell'
    if legacy.is_symlink():
        if legacy.resolve() != (setup.source / 'demos/docker-compose/noa/openshell').resolve():
            raise SetupError('profile view conflicts with an existing owned path')
        legacy.unlink()
    shutil.copytree(ASSETS / 'noa', target, dirs_exist_ok=True)
    shutil.copytree(ASSETS / 'proxy', target, dirs_exist_ok=True)
    for infra in ('docker-compose', 'mini-kube'):
        native = setup.source / 'demos' / infra / 'noa'
        demo = target / 'demos' / infra / 'noa'
        excluded = {'bootstrap', '.local', '.env', '__pycache__'}
        if infra == 'mini-kube':
            excluded.add('runtime')
        for source in native.iterdir():
            if infra == 'docker-compose' and source.name == 'openshell':
                for child in source.iterdir():
                    if child.name not in ('setup.py', 'upstream.json', '__pycache__'):
                        _link(demo / 'openshell' / child.name, child)
                continue
            if source.name not in excluded and not source.name.startswith('.'):
                _link(demo / source.name, source)
        # Existing identity receipts, selections and transitions survive migration.
        # Read-only invocations never create native state.
        if not readonly:
            (native / '.local').mkdir(mode=0o700, exist_ok=True)
        _link(demo / '.local', native / '.local')
    platform = target / 'platform'
    materialize_noa_platform(platform)
    write_private(platform / '.env', setup.config.resolve(setup.app['platform_env']).read_text())
    (platform / '.secrets').mkdir(mode=0o700, exist_ok=True)
    return target


def prepare_owner(setup, view, *, readonly):
    """Keep the enrollment authority path stable when adopting an existing demo."""
    from .profiles import encode_env
    inputs = setup.config.resolve(setup.app['env_file'])
    if not setup.app.get('owner_file'):
        return inputs
    owner = setup.config.resolve(setup.app['owner_file'])
    if not owner.is_file():
        raise SetupError('the original native owner environment is missing; restore it before continuing')
    configured, current = literal_env(inputs), literal_env(owner)
    updates = {key: value for key, value in configured.items() if key not in current or key in setup.app.get('input_keys', [])}
    content = owner.read_text()
    if updates:
        content = content.rstrip('\n') + '\n' + encode_env(updates)
    if readonly:
        result = Path(view) / 'owner.env'
        write_private(result, content)
        return result
    if updates:
        write_private(owner, content)
    return owner


def invocation(setup, action, view, *, recover_mas_id=None, owner=None, **options):
    data, app = setup.config.data, setup.app
    env = environment()
    # Native setup selectors must come from this installation, not another shell's demo.
    for key in list(env):
        if key.startswith(('DEMO_', 'RUNTIME_', 'NOA_K8S_', 'ADAPTER_', 'COMPOSE_', 'OPENSHELL_', 'NOA_OPENSHELL_')) and not key.startswith('NOA_K8S_IMAGE_'):
            env.pop(key, None)
    owner = str(owner or setup.config.resolve(app.get('owner_file') or app['env_file']))
    env.update(PYTHON=sys.executable, IOC_SETUP_ROOT=str(view), IOC_SETUP_SOURCE_ROOT=str(setup.source),
               DEMO_ENV_FILE=owner, NOA_K8S_LLM_ENV=owner,
               DEMO_CFN_DEPLOYMENT_ROOT=str(setup.config.resolve(app['platform_source'])) if app.get('platform_source') else str(view / 'platform'),
               DEMO_ADAPTER=data['adapter'], DEMO_IMAGES=app['images'],
               DEMO_BUILD=str(app['build']).lower(),
               # Existing IDs still run the full pipeline; they bypass registration inside it.
               DEMO_BOOTSTRAP='no' if app.get('platform_only') else 'yes', IOC_SETUP_PLATFORM_MODE=data['platform']['mode'],
               IOC_SETUP_CE_MODE=data['ce']['mode'],
               NOA_K8S_PROFILE=data['kubernetes']['context'],
               NOA_K8S_LINUX_DIR=str(setup.config.state / 'build'),
               IOC_SETUP_LIFECYCLE='1')
    if data['mas']['mode'] == 'existing':
        env['DEMO_IDENTITY_FILE'] = str(setup.config.identity_path)
        env['ADAPTER_IDENTITY_CONFIG'] = str(setup.config.identity_path)
    if recover_mas_id:
        env['DEMO_RECOVER_MAS_ID'] = recover_mas_id
    mapped = {'platform-up': 'cf-start', 'platform-stop': 'cf-stop', 'ce-up': 'register-ce',
              'port-forward': 'port-forward'}.get(action, action)
    infra = 'docker' if data['infra'] == 'docker-compose' else 'mini-kube'
    if action in ('platform-up', 'platform-stop') and data['platform']['mode'] != 'managed':
        raise SetupError('the external platform is not managed by this installation')
    if action == 'ce-up' and data['ce']['mode'] != 'demo':
        raise SetupError('the external CE is not managed by this installation')
    if infra == 'docker' and action == 'port-forward':
        raise SetupError('port-forward is only available for Kubernetes')
    return ['bash', str(view / 'scripts/demos/demo.sh'), 'noa', mapped, data['adapter'], infra], env


def run_profile(setup, action, view, **options):
    readonly = action in ('config', 'images', 'status', 'logs')
    materialize(setup, view, readonly=readonly)
    owner = prepare_owner(setup, view, readonly=readonly)
    argv, env = invocation(setup, action, view, owner=owner, **options)
    if setup.progress:
        setup.progress({'component': 'noa', 'operation': action + ' (' + setup.config.data['adapter'] + ', ' + setup.config.data['infra'] + ')'})
    output = execute(argv, environment=env, timeout=None if action == 'port-forward' else setup.config.data['proxy'].get('timeout', 900), cwd=setup.source)
    result = {'profile': 'noa', 'action': action, 'completed': True}
    if readonly or action == 'verify':
        result['output'] = output
    if action == 'up':
        result['next'] = 'Run ioc-scaling --config ' + shlex.quote(str(setup.config.path)) + ' verify for the application enforcement campaign.'
    return result
