# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Application-owned lifecycle extensions installed in the CLI environment."""
from importlib import metadata
import re

from .config import Config, text
from .errors import SetupError
from .onboarding import fields


def application(path, source):
    fields(source, {'version', 'name', 'runtime', 'proxy', 'mas'}, 'application')
    runtime = fields(source['runtime'], {'type', 'lifecycle', 'launcher'}, 'runtime')
    proxy = fields(source.get('proxy'), {'adapter'}, 'proxy')
    mas = fields(source.get('mas'), {'mode'}, 'mas')
    data = {'schema_version': 1, 'name': text(source.get('name'), 'name'),
            'infra': runtime.get('type'), 'adapter': proxy.get('adapter'), 'mas': mas}
    config = Config(path, data, launcher=text(runtime.get('launcher'), 'runtime.launcher'))
    config.validate()
    return config


def validate(config):
    if not re.fullmatch('[a-z][a-z0-9-]{0,62}', config.launcher):
        raise SetupError('runtime.launcher must name an installed application launcher')
    if config.data['mas'].get('mode') not in ('register', 'existing'):
        raise SetupError('application requires mas.mode register or existing')


def describe(config):
    return {'name': config.data['name'], 'adapter': config.data['adapter'],
            'infra': config.data['infra'], 'mas': config.data['mas']['mode'],
            'launcher': config.launcher, 'lifecycle': 'application'}


def run(config, action, *, dry_run=False, **options):
    if action == 'plan':
        action = options.pop('plan_action', 'up')
        dry_run = True
    if action == 'app':
        action = options.pop('operation', '')
        if dry_run or not re.fullmatch('[a-z][a-z0-9-]{0,62}', action) or action in ('up', 'down', 'doctor', 'status'):
            raise SetupError('select a named application operation', 'arguments')
    elif action not in ('up', 'down', 'doctor', 'status') or (dry_run and action not in ('up', 'down')):
        raise SetupError('application lifecycle supports plan, up, down, doctor, status and app', 'arguments')
    if any(value is not None and value is not False for value in options.values()):
        raise SetupError('unsupported option for application lifecycle', 'arguments')
    matches = list(metadata.entry_points(group='ioc_proxy_cli.launchers', name=config.launcher))
    if len(matches) != 1:
        raise SetupError(f'Install exactly one {config.launcher} launcher in the CLI environment',
                         'launcher_unavailable')
    try:
        launcher = matches[0].load()
    except (ImportError, AttributeError):
        raise SetupError('Cannot import the installed application launcher', 'launcher_unavailable') from None
    result = launcher(config, action, dry_run=dry_run)
    return {**describe(config), 'action': action, 'dry_run': dry_run, **result}
